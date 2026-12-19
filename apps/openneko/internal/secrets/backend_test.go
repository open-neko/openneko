package secrets

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestFileBackendReplacesTheFileWhole(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("OPENNEKO_SECRET_KEY", "test-key")
	if err := Write(Store{"a": {"K": "one"}}, dir); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(Path(dir))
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
	if len(entries) != 1 {
		t.Errorf("the folder holds %d files, want only %s", len(entries), StoreFilename)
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
