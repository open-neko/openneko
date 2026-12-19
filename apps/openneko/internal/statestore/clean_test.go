package statestore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dosco/graphjin/core/v3/fstable"

	"github.com/open-neko/neko/apps/openneko/internal/testpg"
)

func TestCleanRemovesOnlyOldContentThatNoFileNames(t *testing.T) {
	pool := testpg.Pool(t, migration)
	ctx := context.Background()
	bucketRoot := t.TempDir()
	bucket, err := fstable.NewLocal(fstable.LocalConfig{Root: bucketRoot})
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	f := &Folders{Pool: pool, Store: bucket, List: []Folder{{Name: "agents", Root: root}}}
	writeFile(t, root, "skills/a.md", "kept", 0o644)
	writeFile(t, root, "skills/b.md", "first", 0o644)
	if _, err := f.Push(ctx); err != nil {
		t.Fatal(err)
	}
	first := blobKey(digestOf("first"))
	writeFile(t, root, "skills/b.md", "second", 0o644)
	if _, err := f.Push(ctx); err != nil {
		t.Fatal(err)
	}
	if n, err := f.Clean(ctx, time.Hour, 100); err != nil || n != 0 {
		t.Fatalf("a clean in the grace period removed %d: %v", n, err)
	}
	old := time.Now().Add(-2 * time.Hour)
	_ = filepath.Walk(filepath.Join(bucketRoot, "blobs"), func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			_ = os.Chtimes(p, old, old)
		}
		return nil
	})
	n, err := f.Clean(ctx, time.Hour, 100)
	if err != nil || n != 1 {
		t.Fatalf("removed %d: %v", n, err)
	}
	if _, err := bucket.Stat(ctx, first); err == nil {
		t.Fatal("the content that no file names stays")
	}
	for _, body := range []string{"kept", "second"} {
		if _, err := bucket.Stat(ctx, blobKey(digestOf(body))); err != nil {
			t.Fatalf("named content %q went away: %v", body, err)
		}
	}
	other := &Folders{Pool: pool, Store: bucket, List: []Folder{{Name: "agents", Root: t.TempDir()}}}
	if _, err := other.Pull(ctx); err != nil {
		t.Fatalf("a new copy cannot get the files after a clean: %v", err)
	}
}

func digestOf(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}
