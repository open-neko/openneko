package statestore

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/open-neko/neko/apps/openneko/internal/testpg"
)

func TestAPullWritesNoFileThroughALinkAndKeepsSafeModes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need extra rights on Windows")
	}
	pool := testpg.Pool(t, migration, "0185_install_state.sql")
	ctx := context.Background()
	bucket := fakeBucket(t)
	rootA, rootB, outside := t.TempDir(), t.TempDir(), t.TempDir()
	a := &Folders{Pool: pool, Store: bucket, List: []Folder{{Name: "agents", Root: rootA}}}
	writeFile(t, rootA, "org/link/planted.md", "planted\n", 0o644)
	writeFile(t, rootA, "org/skills/run.sh", "#!/bin/sh\n", 0o755)
	writeFile(t, rootA, "org/skills/open.md", "open\n", 0o644)
	if err := os.Chmod(filepath.Join(rootA, "org/skills/run.sh"), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(rootA, "org/skills/open.md"), 0o666); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Push(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `insert into state_file (folder, path, sha256, size, mode, deleted, seq)
		select folder, '../escape.md', sha256, size, mode, false, nextval('state_file_seq') from state_file where path = 'org/skills/open.md'`); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(rootB, "org"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(rootB, "org", "link")); err != nil {
		t.Fatal(err)
	}
	b := &Folders{Pool: pool, Store: bucket, List: []Folder{{Name: "agents", Root: rootB}}}
	got, err := b.Pull(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.Skipped != 2 {
		t.Fatalf("got %+v", got)
	}
	if _, err := os.Stat(filepath.Join(outside, "planted.md")); err == nil {
		t.Fatal("the pull wrote through a link")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(rootB), "escape.md")); err == nil {
		t.Fatal("the pull wrote outside the folder")
	}
	for rel, want := range map[string]os.FileMode{"org/skills/run.sh": 0o755, "org/skills/open.md": 0o644} {
		info, err := os.Stat(filepath.Join(rootB, rel))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != want {
			t.Errorf("%s: mode %v, want %v", rel, info.Mode().Perm(), want)
		}
	}
}
