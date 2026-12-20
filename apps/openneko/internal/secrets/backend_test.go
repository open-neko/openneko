package secrets

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestFileBackendReplacesTheFileWhole(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("OPENNEKO_SECRET_KEY", "test-key")
	if err := Write(Store{"a": {"K": "one"}}, dir); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(Path(dir))
	if err != nil {
		t.Fatal(err)
	}
	before, err := f.Stat()
	_ = f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := Write(Store{"a": {"K": "two"}}, dir); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(Path(dir))
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(before, after) {
		t.Error("the write changed the file in place; it must write a new file and rename it")
	}
	if runtime.GOOS != "windows" && after.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", after.Mode().Perm())
	}
	entries, err := os.ReadDir(filepath.Dir(Path(dir)))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != StoreFilename && e.Name() != StoreFilename+".lock" {
			t.Errorf("the folder holds %s", e.Name())
		}
	}
	got, err := Read(dir)
	if err != nil || got["a"]["K"] != "two" {
		t.Fatalf("got %v %v", got, err)
	}
}

func TestChangeRawRefusesADamagedDocument(t *testing.T) {
	dir := t.TempDir()
	file := Path(dir)
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	called := false
	err := ChangeRaw(dir, func(map[string]json.RawMessage) (bool, error) { called = true; return true, nil })
	if !errors.Is(err, ErrInvalidDocument) || called {
		t.Fatalf("got %v, change called %v", err, called)
	}
	if raw, _ := os.ReadFile(file); string(raw) != "{" {
		t.Errorf("the damaged document changed: %q", raw)
	}
}

func TestFileBackendWaitsForTheLockOfAnotherProcess(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("OPENNEKO_SECRET_KEY", "test-key")
	if err := Write(Store{"a": {"K": "one"}}, dir); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(filepath.Dir(Path(dir)), "."+StoreFilename+".123.tmp")
	if err := os.WriteFile(stale, []byte(`{"a":{"K":"leaked"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	swept.Delete(Path(dir))
	held, err := os.OpenFile(Path(dir)+".lock", os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := waitForLock(held); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- Write(Store{"a": {"K": "two"}}, dir) }()
	select {
	case err := <-done:
		t.Fatalf("the write did not wait for the lock: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	_ = held.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got, err := Read(dir); err != nil || got["a"]["K"] != "two" {
		t.Fatalf("got %v %v", got, err)
	}
	if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the temporary file of a stopped writer stays: %v", err)
	}
	if info, err := os.Stat(Path(dir)); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v %v", info, err)
	}
}

func TestFileBackendStopsWaitingAndNamesTheHolder(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("OPENNEKO_SECRET_KEY", "test-key")
	if err := Write(Store{"a": {"K": "one"}}, dir); err != nil {
		t.Fatal(err)
	}
	held, err := os.OpenFile(Path(dir)+".lock", os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if err := waitForLock(held); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	err = Write(Store{"a": {"K": "two"}}, dir)
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("process %d", os.Getpid())) || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("a write behind a held lock: %v", err)
	}
	if waited := time.Since(start); waited < lockWait || waited > lockWait+5*time.Second {
		t.Fatalf("waited %v", waited)
	}
	if got, err := Read(dir); err != nil || got["a"]["K"] != "one" {
		t.Fatalf("got %v %v", got, err)
	}
}
