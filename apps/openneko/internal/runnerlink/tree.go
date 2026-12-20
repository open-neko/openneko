package runnerlink

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/open-neko/openneko/apps/ax-harness/serve"
)

const (
	MaxFile  = 32 << 20
	MaxTotal = 256 << 20
	MaxFiles = 20000
	MaxLine  = 48 << 20

	tempPrefix = ".openneko-link-"
)

// Frame is one folder frame of a link: "file" carries one file, "gone" names
// a file that the sender removed, "files_end" ends the files of the start.
type Frame struct {
	Type   string `json:"type"`
	Folder int    `json:"folder"`
	Path   string `json:"path,omitempty"`
	Mode   uint32 `json:"mode,omitempty"`
	Data   []byte `json:"data,omitempty"`
}

const (
	frameFile     = "file"
	frameGone     = "gone"
	frameFilesEnd = "files_end"
)

// Folders lists the folders of the turn of environ, without a folder that
// lies inside another of them.
func Folders(environ []string) []string {
	all := serve.RunnerFolders(environ)
	slices.SortFunc(all, func(a, b string) int { return len(a) - len(b) })
	var out []string
	for _, dir := range all {
		inside := false
		for _, kept := range out {
			if dir == kept || strings.HasPrefix(dir, kept+string(filepath.Separator)) {
				inside = true
				break
			}
		}
		if !inside {
			out = append(out, dir)
		}
	}
	return out
}

type mark struct {
	size int64
	mod  time.Time
	sum  string
}

// Tree is the files of a turn's folders on one side of a link. It sends the
// files that changed since its last send, and applies the files of the
// other side only inside its folders.
type Tree struct {
	Roots []string

	mu    sync.Mutex
	marks []map[string]mark
	bytes int64
	files int
}

func NewTree(roots []string) *Tree {
	t := &Tree{Roots: roots, marks: make([]map[string]mark, len(roots))}
	for i := range t.marks {
		t.marks[i] = map[string]mark{}
	}
	return t
}

// Send writes a frame for each file that is new or changed since the last
// send or apply, and a gone frame for each file that went away. It skips
// links and other files that are not regular.
func (t *Tree) Send(write func(Frame) error) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	var sent int64
	for i, root := range t.Roots {
		present := map[string]bool{}
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				return err
			}
			if !d.Type().IsRegular() || strings.HasPrefix(d.Name(), tempPrefix) {
				return nil
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			info, err := d.Info()
			if err != nil {
				return nil
			}
			present[rel] = true
			known, had := t.marks[i][rel]
			if had && info.Size() == known.size && info.ModTime().Equal(known.mod) {
				return nil
			}
			if info.Size() > MaxFile {
				return fmt.Errorf("the file %s is larger than %d MB", rel, MaxFile>>20)
			}
			data, err := readCapped(p, MaxFile)
			if err != nil {
				return err
			}
			sum := digest(data)
			m := mark{size: info.Size(), mod: info.ModTime(), sum: sum}
			if had && known.sum == sum {
				t.marks[i][rel] = m
				return nil
			}
			if sent += int64(len(data)); sent > MaxTotal {
				return fmt.Errorf("the files of the turn are larger than %d MB", MaxTotal>>20)
			}
			if err := write(Frame{Type: frameFile, Folder: i, Path: rel, Mode: uint32(info.Mode().Perm()), Data: data}); err != nil {
				return err
			}
			t.marks[i][rel] = m
			return nil
		})
		if err != nil {
			return err
		}
		for rel := range t.marks[i] {
			if present[rel] {
				continue
			}
			if err := write(Frame{Type: frameGone, Folder: i, Path: rel}); err != nil {
				return err
			}
			delete(t.marks[i], rel)
		}
	}
	return nil
}

// Apply writes one frame of the other side into its folder. It refuses a
// path that leaves the folder, a path through a link, a file that is too
// large, and more files or bytes than one turn may move.
func (t *Tree) Apply(f Frame) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if f.Folder < 0 || f.Folder >= len(t.Roots) {
		return fmt.Errorf("the folder %d is not a folder of the turn", f.Folder)
	}
	root := t.Roots[f.Folder]
	local, ok := insidePath(root, f.Path)
	if !ok {
		return fmt.Errorf("the path %q leaves the folder of the turn", f.Path)
	}
	if err := noLinkOnPath(root, f.Path, f.Type == frameFile); err != nil {
		return err
	}
	switch f.Type {
	case frameGone:
		info, err := os.Lstat(local)
		if err == nil && info.Mode().IsRegular() {
			if err := os.Remove(local); err != nil {
				return err
			}
		}
		delete(t.marks[f.Folder], f.Path)
		return nil
	case frameFile:
	default:
		return fmt.Errorf("unknown folder frame %q", f.Type)
	}
	if len(f.Data) > MaxFile {
		return fmt.Errorf("the file %s is larger than %d MB", f.Path, MaxFile>>20)
	}
	t.bytes += int64(len(f.Data))
	t.files++
	if t.bytes > MaxTotal || t.files > MaxFiles {
		return fmt.Errorf("the turn moved more than %d files or %d MB", MaxFiles, MaxTotal>>20)
	}
	if info, err := os.Lstat(local); err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("the path %s is not a plain file", f.Path)
	}
	mode := fs.FileMode(f.Mode) & 0o755
	if mode == 0 {
		mode = 0o644
	}
	tmp, err := os.CreateTemp(filepath.Dir(local), tempPrefix+"*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(f.Data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), mode)
	}
	if err == nil {
		err = os.Rename(tmp.Name(), local)
	}
	if err != nil {
		return err
	}
	info, err := os.Lstat(local)
	if err != nil {
		return err
	}
	t.marks[f.Folder][f.Path] = mark{size: info.Size(), mod: info.ModTime(), sum: digest(f.Data)}
	return nil
}

// insidePath refuses an empty, absolute or dotted path.
func insidePath(root, rel string) (string, bool) {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, "\\") || strings.Contains(rel, "\x00") || strings.Contains(rel, ":") && filepath.Separator == '\\' {
		return "", false
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", false
		}
	}
	return filepath.Join(root, filepath.FromSlash(rel)), true
}

// noLinkOnPath refuses a folder on the path that is a link or a file. With
// create, it makes the missing folders.
func noLinkOnPath(root, rel string, create bool) error {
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
			if err := os.Mkdir(dir, 0o755); err != nil {
				return err
			}
		case err != nil:
			return err
		case !info.IsDir():
			return fmt.Errorf("the path %s passes through a link or a file", rel)
		}
	}
	return nil
}

func readCapped(p string, limit int64) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err == nil && int64(len(data)) > limit {
		err = fmt.Errorf("the file %s is larger than %d MB", p, limit>>20)
	}
	return data, err
}

func digest(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// frameType reads the type of one protocol line.
func frameType(line []byte) string {
	var f struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(line, &f)
	return f.Type
}
