package statestore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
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

const (
	tempPrefix = ".openneko-sync-"
	lockWait   = "15s"
)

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

	slots            sync.Once
	pulling, pushing chan struct{}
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

var (
	errBadRow = errors.New("the file cannot be written here")
	errRetry  = errors.New("the file cannot be written here now")
)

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
// its content; the next push sends it. Pull waits for another pull at most
// until ctx ends.
func (f *Folders) Pull(ctx context.Context) (Moved, error) {
	release, err := f.enter(ctx, &f.pulling)
	if err != nil {
		return Moved{}, err
	}
	defer release()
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

// enter takes one of the two pass slots, or returns when ctx ends first.
func (f *Folders) enter(ctx context.Context, slot *chan struct{}) (func(), error) {
	f.slots.Do(func() {
		f.pulling = make(chan struct{}, 1)
		f.pushing = make(chan struct{}, 1)
	})
	ch := *slot
	select {
	case ch <- struct{}{}:
		return func() { <-ch }, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("another pass of the shared folders still runs: %w", ctx.Err())
	}
}

type fileRow struct {
	path, sum string
	size      int64
	mode      int32
	deleted   bool
	seq       int64
}

type skipNote struct {
	path string
	err  error
}

func (f *Folders) pull(ctx context.Context, fo Folder) (Moved, error) {
	f.mu.Lock()
	seen := f.folder(fo.Name).seen
	f.mu.Unlock()
	rows, err := f.Pool.Query(ctx, `select path, sha256, size, mode, deleted, seq from state_file
		where folder = $1 and seq > $2 order by seq`, fo.Name, seen)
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
	var notes []skipNote
	var fetched []string
	var retryFrom int64
	defer func() {
		if retryFrom > 0 {
			f.mu.Lock()
			st := f.folder(fo.Name)
			st.seen = min(st.seen, retryFrom-1)
			f.mu.Unlock()
		}
		for _, n := range notes {
			f.noteSkipped(ctx, fo.Name, n.path, n.err)
		}
		for _, rel := range fetched {
			f.clearSkipped(ctx, fo.Name, rel)
		}
	}()
	passOver := func(r fileRow, err error) bool {
		switch {
		case errors.Is(err, errBadRow):
			f.skip(fo.Name, r, &moved, &notes, err)
		case errors.Is(err, errRetry):
			if retryFrom == 0 {
				retryFrom = r.seq
			}
			moved.Skipped++
			notes = append(notes, skipNote{path: r.path, err: err})
		default:
			return false
		}
		return true
	}
	for _, r := range list {
		local, ok := localPath(fo.Root, r.path)
		if !ok {
			f.skip(fo.Name, r, &moved, &notes, errors.New("the path leaves the folder"))
			continue
		}
		if err := parents(fo.Root, r.path, false); err != nil {
			passOver(r, err)
			continue
		}
		before, need, err := f.settle(fo.Name, local, r, &moved)
		if err != nil {
			passOver(r, err)
			continue
		}
		if !need {
			continue
		}
		tmp, err := f.fetch(ctx, fo.Root, local, r)
		if passOver(r, err) {
			continue
		}
		if err != nil {
			return moved, fmt.Errorf("%s: %w", r.path, err)
		}
		if err := f.place(fo.Name, local, tmp, before, r); passOver(r, err) {
			continue
		} else if err != nil {
			return moved, fmt.Errorf("%s: %w", r.path, err)
		}
		fetched = append(fetched, r.path)
		moved.Files++
		moved.Bytes += r.size
	}
	return moved, nil
}

func (f *Folders) skip(folder string, r fileRow, moved *Moved, notes *[]skipNote, err error) {
	f.mu.Lock()
	f.folder(folder).seen = r.seq
	f.mu.Unlock()
	moved.Skipped++
	*notes = append(*notes, skipNote{path: r.path, err: err})
}

// localStat is what pull saw of a local file before it fetched new content.
type localStat struct {
	exists bool
	size   int64
	mod    time.Time
}

// settle handles a row that needs no content from the bucket, and reports
// whether the row needs a fetch.
func (f *Folders) settle(folder, local string, r fileRow, moved *Moved) (localStat, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st := f.folder(folder)
	known, had := st.files[r.path]
	info, statErr := os.Lstat(local)
	exists := statErr == nil && info.Mode().IsRegular()
	advance := func() { st.seen = r.seq }
	if exists && (!had || info.Size() != known.size || !info.ModTime().Equal(known.mod)) {
		sum, err := fileSum(local)
		if err != nil {
			return localStat{}, false, fmt.Errorf("%w: %w", errRetry, err)
		}
		advance()
		if sum == r.sum {
			st.files[r.path] = mark{size: info.Size(), mod: info.ModTime(), sum: sum}
		}
		return localStat{}, false, nil
	}
	if had && statErr != nil && errors.Is(statErr, fs.ErrNotExist) {
		advance()
		return localStat{}, false, nil
	}
	if r.deleted {
		if exists {
			if err := os.Remove(local); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return localStat{}, false, fmt.Errorf("%w: %w", errRetry, err)
			}
			moved.Removed++
		}
		delete(st.files, r.path)
		advance()
		return localStat{}, false, nil
	}
	if had && exists && known.sum == r.sum {
		advance()
		return localStat{}, false, nil
	}
	if exists {
		return localStat{exists: true, size: info.Size(), mod: info.ModTime()}, true, nil
	}
	return localStat{}, true, nil
}

// place moves fetched content into place when the local file did not
// change during the fetch.
func (f *Folders) place(folder, local, tmp string, before localStat, r fileRow) error {
	defer os.Remove(tmp)
	f.mu.Lock()
	defer f.mu.Unlock()
	st := f.folder(folder)
	info, statErr := os.Lstat(local)
	now := localStat{}
	if statErr == nil && info.Mode().IsRegular() {
		now = localStat{exists: true, size: info.Size(), mod: info.ModTime()}
	}
	if now != before {
		st.seen = r.seq
		return nil
	}
	if err := os.Rename(tmp, local); err != nil {
		if info, serr := os.Lstat(local); serr == nil && !info.Mode().IsRegular() {
			return fmt.Errorf("%w: %w", errBadRow, err)
		}
		return fmt.Errorf("%w: %w", errRetry, err)
	}
	info, err := os.Stat(local)
	if err != nil {
		return err
	}
	st.files[r.path] = mark{size: info.Size(), mod: info.ModTime(), sum: r.sum}
	st.seen = r.seq
	return nil
}

// fetch writes the content of a row into a new file beside local and
// returns its path.
func (f *Folders) fetch(ctx context.Context, root, local string, r fileRow) (string, error) {
	body, _, err := f.Store.Get(ctx, blobKey(r.sum))
	if errors.Is(err, fstable.ErrNotFound) {
		return "", fmt.Errorf("%w: the bucket does not hold its content", errBadRow)
	}
	if err != nil {
		return "", err
	}
	defer body.Close()
	if err := parents(root, r.path, true); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(filepath.Dir(local), tempPrefix+"*")
	if err != nil {
		return "", fmt.Errorf("%w: %w", errRetry, err)
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(tmp, h), body)
	if cerr := tmp.Close(); err == nil && cerr != nil {
		err = fmt.Errorf("%w: %w", errRetry, cerr)
	}
	if err == nil && hex.EncodeToString(h.Sum(nil)) != r.sum {
		err = fmt.Errorf("%w: the bucket holds other content than the database names", errBadRow)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return "", err
	}
	_ = os.Chmod(tmp.Name(), fileMode(r.mode))
	return tmp.Name(), nil
}

// Push sends each local file that changed since the last pass, and marks
// each local file that went away as removed. Push waits for another push
// at most until ctx ends.
func (f *Folders) Push(ctx context.Context) (Moved, error) {
	release, err := f.enter(ctx, &f.pushing)
	if err != nil {
		return Moved{}, err
	}
	defer release()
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
	f.mu.Lock()
	snapshot := maps.Clone(f.folder(fo.Name).files)
	f.mu.Unlock()
	var walked []change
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
		known, had := snapshot[rel]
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
		walked = append(walked, change{rel: rel, m: mark{size: info.Size(), mod: info.ModTime(), sum: sum}, mode: int32(info.Mode().Perm())})
		return nil
	})
	if err != nil {
		return Moved{}, err
	}
	var changed []change
	var gone []string
	f.mu.Lock()
	st := f.folder(fo.Name)
	for _, c := range walked {
		current, had := st.files[c.rel]
		if current != snapshot[c.rel] {
			continue
		}
		if had && current.sum == c.m.sum {
			st.files[c.rel] = c.m
			continue
		}
		changed = append(changed, c)
	}
	for rel, m := range st.files {
		if !present[rel] && snapshot[rel] == m {
			if _, err := os.Lstat(filepath.Join(fo.Root, filepath.FromSlash(rel))); errors.Is(err, fs.ErrNotExist) {
				gone = append(gone, rel)
			}
		}
	}
	f.mu.Unlock()
	if len(changed) == 0 && len(gone) == 0 {
		return Moved{}, nil
	}
	for _, c := range changed {
		if err := f.upload(ctx, filepath.Join(fo.Root, filepath.FromSlash(c.rel)), c.m.sum); err != nil {
			return Moved{}, fmt.Errorf("%s: %w", c.rel, err)
		}
	}
	err = pgx.BeginFunc(ctx, f.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `set local lock_timeout = '`+lockWait+`'`); err != nil {
			return err
		}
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
	f.mu.Lock()
	for _, c := range changed {
		if st.files[c.rel] == snapshot[c.rel] {
			st.files[c.rel] = c.m
		}
		moved.Files++
		moved.Bytes += c.m.size
	}
	for _, rel := range gone {
		if st.files[rel] == snapshot[rel] {
			delete(st.files, rel)
		}
		moved.Removed++
	}
	f.mu.Unlock()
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
	if rel == "" || strings.HasPrefix(rel, "/") || strings.ContainsAny(rel, "\\:\x00") {
		return "", false
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", false
		}
	}
	native := filepath.FromSlash(rel)
	if filepath.IsAbs(native) || filepath.VolumeName(native) != "" {
		return "", false
	}
	return filepath.Join(root, native), true
}

// parents refuses a path whose folders below root hold a link or a file,
// and makes the missing folders when create is true.
func parents(root, rel string, create bool) error {
	segs := strings.Split(rel, "/")
	dir := root
	for _, seg := range segs[:len(segs)-1] {
		dir = filepath.Join(dir, seg)
		info, err := os.Lstat(dir)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if !create {
				return nil
			}
			if err := os.Mkdir(dir, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
				return fmt.Errorf("%w: %w", errRetry, err)
			}
		case err != nil:
			return fmt.Errorf("%w: %w", errRetry, err)
		case !info.IsDir():
			return fmt.Errorf("%w: the path %s passes through a link or a file", errBadRow, rel)
		}
	}
	return nil
}

// fileMode keeps only the run bit of a mode from the database.
func fileMode(mode int32) fs.FileMode {
	if fs.FileMode(mode)&0o111 != 0 {
		return 0o755
	}
	return 0o644
}
