package statestore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dosco/graphjin/core/v3/fstable"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const tempPrefix = ".openneko-sync-"

// Folder is one local folder that the bucket keeps. Skip leaves out a file
// by its path inside the folder, with forward slashes.
type Folder struct {
	Name string
	Root string
	Skip func(rel string) bool
}

// DeepORGFolder is the DeepORG folder at root, without the signal files
// between web and serve.
func DeepORGFolder(root string) Folder {
	return Folder{Name: "deeporg", Root: root, Skip: func(rel string) bool {
		return strings.HasPrefix(rel, ".openneko-graphjin") || rel == "state"
	}}
}

// Folders keeps local folders in step with the bucket. Postgres lists each
// file with its SHA-256; the bucket holds each content once, under that
// SHA-256. Each copy of web sends its own changes and gets the changes of
// the others. When two copies change one file, the later send wins.
type Folders struct {
	Pool  *pgxpool.Pool
	Store fstable.Backend
	List  []Folder

	mu      sync.Mutex
	state   map[string]*folderState
	skipped map[string]bool
}

type folderState struct {
	seen  int64
	files map[string]mark
}

type mark struct {
	size int64
	mod  time.Time
	sum  string
}

// Moved counts what one pass got or sent. Skipped counts the files that a
// pull could not write and passed over.
type Moved struct {
	Files   int
	Removed int
	Skipped int
	Bytes   int64
}

func (m *Moved) add(o Moved) {
	m.Files, m.Removed, m.Skipped, m.Bytes = m.Files+o.Files, m.Removed+o.Removed, m.Skipped+o.Skipped, m.Bytes+o.Bytes
}

var errBadRow = errors.New("the file cannot be written here")

func (f *Folders) folder(name string) *folderState {
	if f.state == nil {
		f.state = map[string]*folderState{}
	}
	st := f.state[name]
	if st == nil {
		st = &folderState{files: map[string]mark{}}
		f.state[name] = st
	}
	return st
}

// Sync gets the changes of the other copies, then sends the local changes.
// A failed pull does not stop the send.
func (f *Folders) Sync(ctx context.Context) (got, sent Moved, err error) {
	got, pullErr := f.Pull(ctx)
	sent, pushErr := f.Push(ctx)
	return got, sent, errors.Join(pullErr, pushErr)
}

// Pull writes into the local folders each change that another copy sent
// since the last pull. A local file that changed since the last pass keeps
// its content; the next push sends it.
func (f *Folders) Pull(ctx context.Context) (Moved, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var total Moved
	for _, fo := range f.List {
		moved, err := f.pull(ctx, fo)
		total.add(moved)
		if err != nil {
			return total, fmt.Errorf("get the folder %s: %w", fo.Name, err)
		}
	}
	return total, nil
}

type fileRow struct {
	path, sum string
	size      int64
	mode      int32
	deleted   bool
	seq       int64
}

func (f *Folders) pull(ctx context.Context, fo Folder) (Moved, error) {
	st := f.folder(fo.Name)
	rows, err := f.Pool.Query(ctx, `select path, sha256, size, mode, deleted, seq from state_file
		where folder = $1 and seq > $2 order by seq`, fo.Name, st.seen)
	if err != nil {
		return Moved{}, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (fileRow, error) {
		var r fileRow
		return r, row.Scan(&r.path, &r.sum, &r.size, &r.mode, &r.deleted, &r.seq)
	})
	if err != nil {
		return Moved{}, err
	}
	var moved Moved
	skip := func(r fileRow, err error) {
		moved.Skipped++
		st.seen = r.seq
		f.noteSkipped(ctx, fo.Name, r.path, err)
	}
	for _, r := range list {
		local, ok := localPath(fo.Root, r.path)
		if !ok {
			skip(r, errors.New("the path leaves the folder"))
			continue
		}
		known, had := st.files[r.path]
		info, statErr := os.Lstat(local)
		exists := statErr == nil && info.Mode().IsRegular()
		if exists && (!had || info.Size() != known.size || !info.ModTime().Equal(known.mod)) {
			sum, err := fileSum(local)
			if err != nil {
				skip(r, err)
				continue
			}
			st.seen = r.seq
			if sum == r.sum {
				st.files[r.path] = mark{size: info.Size(), mod: info.ModTime(), sum: sum}
			}
			continue
		}
		if had && statErr != nil && errors.Is(statErr, fs.ErrNotExist) {
			st.seen = r.seq
			continue
		}
		if r.deleted {
			if exists {
				if err := os.Remove(local); err != nil && !errors.Is(err, fs.ErrNotExist) {
					skip(r, err)
					continue
				}
				moved.Removed++
			}
			delete(st.files, r.path)
			st.seen = r.seq
			continue
		}
		if had && exists && known.sum == r.sum {
			st.seen = r.seq
			continue
		}
		m, err := f.fetch(ctx, local, r)
		if errors.Is(err, errBadRow) {
			skip(r, err)
			continue
		}
		if err != nil {
			return moved, fmt.Errorf("%s: %w", r.path, err)
		}
		f.clearSkipped(ctx, fo.Name, r.path)
		st.files[r.path] = m
		moved.Files++
		moved.Bytes += r.size
		st.seen = r.seq
	}
	return moved, nil
}

func (f *Folders) fetch(ctx context.Context, local string, r fileRow) (mark, error) {
	body, _, err := f.Store.Get(ctx, blobKey(r.sum))
	if errors.Is(err, fstable.ErrNotFound) {
		return mark{}, fmt.Errorf("%w: the bucket does not hold its content", errBadRow)
	}
	if err != nil {
		return mark{}, err
	}
	defer body.Close()
	if err := os.MkdirAll(filepath.Dir(local), 0o755); err != nil {
		return mark{}, fmt.Errorf("%w: %w", errBadRow, err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(local), tempPrefix+"*")
	if err != nil {
		return mark{}, fmt.Errorf("%w: %w", errBadRow, err)
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(tmp, h), body)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return mark{}, err
	}
	if hex.EncodeToString(h.Sum(nil)) != r.sum {
		return mark{}, fmt.Errorf("%w: the bucket holds other content than the database names", errBadRow)
	}
	_ = os.Chmod(tmp.Name(), fs.FileMode(r.mode)&fs.ModePerm)
	if err := os.Rename(tmp.Name(), local); err != nil {
		return mark{}, fmt.Errorf("%w: %w", errBadRow, err)
	}
	info, err := os.Stat(local)
	if err != nil {
		return mark{}, err
	}
	return mark{size: info.Size(), mod: info.ModTime(), sum: r.sum}, nil
}

// Push sends each local file that changed since the last pass, and marks
// each local file that went away as removed.
func (f *Folders) Push(ctx context.Context) (Moved, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var total Moved
	for _, fo := range f.List {
		moved, err := f.push(ctx, fo)
		total.add(moved)
		if err != nil {
			return total, fmt.Errorf("send the folder %s: %w", fo.Name, err)
		}
	}
	return total, nil
}

type change struct {
	rel  string
	m    mark
	mode int32
}

func (f *Folders) push(ctx context.Context, fo Folder) (Moved, error) {
	st := f.folder(fo.Name)
	var changed []change
	present := map[string]bool{}
	err := filepath.WalkDir(fo.Root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if !d.Type().IsRegular() || strings.HasPrefix(d.Name(), tempPrefix) {
			return nil
		}
		rel, err := filepath.Rel(fo.Root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if fo.Skip != nil && fo.Skip(rel) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		present[rel] = true
		known, had := st.files[rel]
		if had && info.Size() == known.size && info.ModTime().Equal(known.mod) {
			return nil
		}
		sum, err := fileSum(p)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				delete(present, rel)
				return nil
			}
			return err
		}
		m := mark{size: info.Size(), mod: info.ModTime(), sum: sum}
		if had && known.sum == sum {
			st.files[rel] = m
			return nil
		}
		if err := f.upload(ctx, p, sum); err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		changed = append(changed, change{rel: rel, m: m, mode: int32(info.Mode().Perm())})
		return nil
	})
	if err != nil {
		return Moved{}, err
	}
	var gone []string
	for rel := range st.files {
		if !present[rel] {
			gone = append(gone, rel)
		}
	}
	if len(changed) == 0 && len(gone) == 0 {
		return Moved{}, nil
	}
	err = pgx.BeginFunc(ctx, f.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock_shared(hashtextextended($1, 0))`, cleanLockKey); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended($1, 0))`, "openneko.state_file:"+fo.Name); err != nil {
			return err
		}
		for _, c := range changed {
			if _, err := f.Store.Stat(ctx, blobKey(c.m.sum)); err != nil {
				return fmt.Errorf("%s: the bucket lost the content before the send ended; the next send tries again: %w", c.rel, err)
			}
		}
		for _, c := range changed {
			if _, err := tx.Exec(ctx, `insert into state_file (folder, path, sha256, size, mode, deleted, seq)
				values ($1, $2, $3, $4, $5, false, nextval('state_file_seq'))
				on conflict (folder, path) do update set sha256 = excluded.sha256, size = excluded.size, mode = excluded.mode,
					deleted = false, seq = excluded.seq, updated_at = now()`, fo.Name, c.rel, c.m.sum, c.m.size, c.mode); err != nil {
				return err
			}
		}
		for _, rel := range gone {
			if _, err := tx.Exec(ctx, `update state_file set deleted = true, sha256 = '', size = 0, seq = nextval('state_file_seq'), updated_at = now()
				where folder = $1 and path = $2 and not deleted`, fo.Name, rel); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Moved{}, err
	}
	var moved Moved
	for _, c := range changed {
		st.files[c.rel] = c.m
		moved.Files++
		moved.Bytes += c.m.size
	}
	for _, rel := range gone {
		delete(st.files, rel)
		moved.Removed++
	}
	return moved, nil
}

func (f *Folders) upload(ctx context.Context, local, sum string) error {
	key := blobKey(sum)
	if _, err := f.Store.Stat(ctx, key); err == nil {
		return nil
	} else if !errors.Is(err, fstable.ErrNotFound) {
		return err
	}
	file, err := os.Open(local)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = f.Store.Put(ctx, key, file, fstable.PutMeta{ContentType: "application/octet-stream"})
	return err
}

// Run keeps the folders in step every interval and at each kick, until
// ctx ends. Then it sends the last local changes.
func (f *Folders) Run(ctx context.Context, every time.Duration, kick <-chan struct{}, logf func(string, ...any)) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	var lastErr string
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-kick:
		}
		got, _, err := f.Sync(ctx)
		if got.Skipped > 0 {
			logf("openneko web: %d shared file(s) could not be written here and were passed over; see the diagnosis report", got.Skipped)
		}
		if err != nil && ctx.Err() == nil {
			if msg := err.Error(); msg != lastErr {
				logf("openneko web: the shared folders are not in step: %v", err)
				lastErr = msg
			}
		} else {
			lastErr = ""
		}
	}
}

func blobKey(sum string) string { return path.Join("blobs", sum[:2], sum) }

func fileSum(p string) (string, error) {
	file, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer file.Close()
	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// localPath refuses a path that leaves the folder.
func localPath(root, rel string) (string, bool) {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, "\\") || strings.Contains(rel, "\x00") {
		return "", false
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", false
		}
	}
	return filepath.Join(root, filepath.FromSlash(rel)), true
}
