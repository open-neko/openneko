package secrets

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/open-neko/neko/apps/openneko/internal/ownonly"
)

// Backend holds the secrets document: secrets.json on the local disk by
// default, or a shared store that more than one copy of web can use.
type Backend interface {
	// Load returns the document, or nil when there is none.
	Load(dir string) ([]byte, error)
	// Update runs change on the current document and saves its result while
	// no other writer can change the document. A nil result saves nothing.
	Update(dir string, change func(current []byte) ([]byte, error)) error
	// Stamp changes each time the document changes.
	Stamp(dir string) string
}

var (
	backendMu sync.RWMutex
	backend   Backend = FileBackend{}
)

// Use makes b the backend of this process; nil restores the local file.
func Use(b Backend) {
	if b == nil {
		b = FileBackend{}
	}
	backendMu.Lock()
	backend = b
	backendMu.Unlock()
}

// Current is the backend of this process.
func Current() Backend {
	backendMu.RLock()
	defer backendMu.RUnlock()
	return backend
}

// FileBackend keeps the document in secrets.json in the config folder.
type FileBackend struct{}

var fileMu sync.Mutex

func (FileBackend) Load(dir string) ([]byte, error) {
	raw, err := os.ReadFile(Path(dir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return raw, err
}

func (f FileBackend) Update(dir string, change func([]byte) ([]byte, error)) error {
	fileMu.Lock()
	defer fileMu.Unlock()
	file := Path(dir)
	if err := ownonly.Mkdir(filepath.Dir(file)); err != nil {
		return err
	}
	unlock, err := lockStore(file)
	if err != nil {
		return err
	}
	defer unlock()
	current, err := f.Load(dir)
	if err != nil {
		return err
	}
	next, err := change(current)
	if err != nil || next == nil {
		return err
	}
	return replaceFile(file, next)
}

var swept sync.Map

// lockStore holds the lock file of the secrets document, so that two
// processes never change the document at the same time. The first holder
// in a process removes the temporary files of a writer that stopped.
func lockStore(file string) (func(), error) {
	if target, err := filepath.EvalSymlinks(file); err == nil {
		file = target
	}
	lock, err := os.OpenFile(file+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := waitForLock(lock); err != nil {
		_ = lock.Close()
		return nil, err
	}
	if _, done := swept.LoadOrStore(file, true); !done {
		stale, _ := filepath.Glob(filepath.Join(filepath.Dir(file), "."+StoreFilename+".*.tmp"))
		for _, name := range stale {
			_ = os.Remove(name)
		}
	}
	return func() { _ = lock.Close() }, nil
}

// lockWait is how long a change waits for another program that changes the
// saved settings.
const lockWait = 10 * time.Second

// holderAt is where the holder of the lock writes its name, after the byte
// that the lock covers.
const holderAt = 8

func waitForLock(lock *os.File) error {
	deadline := time.Now().Add(lockWait)
	for {
		ok, err := tryLockFile(lock)
		if err != nil {
			return fmt.Errorf("lock the saved settings: %w", err)
		}
		if ok {
			name := fmt.Sprintf("%s (process %d)", filepath.Base(os.Args[0]), os.Getpid())
			if lock.Truncate(holderAt) == nil {
				_, _ = lock.WriteAt([]byte(name), holderAt)
			}
			return nil
		}
		if time.Now().After(deadline) {
			holder := "another OpenNeko program"
			buf := make([]byte, 200)
			if n, _ := lock.ReadAt(buf, holderAt); n > 0 {
				holder = strings.TrimSpace(string(buf[:n]))
			}
			return fmt.Errorf("the saved settings are busy: %s has changed them for more than %d seconds. Wait for it to end, or stop it, then try again", holder, int(lockWait/time.Second))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// replaceFile writes body to a new file in the same folder and renames it
// over file, so a reader sees the old or the new document, never a part.
func replaceFile(file string, body []byte) (err error) {
	if target, lerr := filepath.EvalSymlinks(file); lerr == nil {
		file = target
	}
	dir := filepath.Dir(file)
	tmp, err := os.CreateTemp(dir, "."+StoreFilename+".*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(name)
		}
	}()
	if err = tmp.Chmod(0o600); err != nil && runtime.GOOS != "windows" {
		return err
	}
	if _, err = tmp.Write(body); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = ownonly.Set(name); err != nil {
		return err
	}
	if err = renameOver(name, file); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		if d, derr := os.Open(dir); derr == nil {
			_ = d.Sync()
			_ = d.Close()
		}
	}
	return nil
}

func (FileBackend) Stamp(dir string) string {
	info, err := os.Stat(Path(dir))
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%d:%d", info.ModTime().UnixNano(), info.Size())
}
