package statestore

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/dosco/graphjin/core/v3/fstable"

	"github.com/open-neko/neko/apps/openneko/internal/testpg"
)

type failingGets struct {
	fstable.Backend
	fail bool
}

func (b *failingGets) Get(ctx context.Context, key string) (io.ReadCloser, fstable.Entry, error) {
	if b.fail {
		return nil, fstable.Entry{}, errors.New("the bucket does not answer")
	}
	return b.Backend.Get(ctx, key)
}

func TestAPullPassesOverABadFileAndTheCopyStillSends(t *testing.T) {
	pool := testpg.Pool(t, migration, "0185_install_state.sql")
	ctx := context.Background()
	bucket := fakeBucket(t)
	rootA, rootB := t.TempDir(), t.TempDir()
	a := &Folders{Pool: pool, Store: bucket, List: []Folder{{Name: "agents", Root: rootA}}}
	writeFile(t, rootA, "org/skills/a/SKILL.md", "# A\n", 0o644)
	writeFile(t, rootA, "org/skills/b/SKILL.md", "# B\n", 0o644)
	writeFile(t, rootA, "org/memory/c.md", "C\n", 0o644)
	if _, err := a.Push(ctx); err != nil {
		t.Fatal(err)
	}
	if err := bucket.Delete(ctx, blobKey(digestOf("# B\n"))); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(rootB, "org", "memory", "c.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	b := &Folders{Pool: pool, Store: bucket, List: []Folder{{Name: "agents", Root: rootB}}}
	got, err := b.Pull(ctx)
	if err != nil {
		t.Fatalf("one bad file stopped the pull: %v", err)
	}
	if got.Files != 1 || got.Skipped != 2 {
		t.Fatalf("got %+v", got)
	}
	if body := readFile(t, rootB, "org/skills/a/SKILL.md"); body != "# A\n" {
		t.Fatalf("the good file reads %q", body)
	}
	skipped, err := SkippedFiles(ctx, pool)
	if err != nil || len(skipped) != 2 || skipped["agents/org/skills/b/SKILL.md"] == "" || skipped["agents/org/memory/c.md"] == "" {
		t.Fatalf("recorded %v %v", skipped, err)
	}
	if again, err := b.Pull(ctx); err != nil || again.Skipped != 0 {
		t.Fatalf("the pull did not move past the bad files: %+v %v", again, err)
	}

	flaky := &failingGets{Backend: bucket}
	c := &Folders{Pool: pool, Store: flaky, List: []Folder{{Name: "agents", Root: t.TempDir()}}}
	flaky.fail = true
	writeFile(t, c.List[0].Root, "org/uploads/new.csv", "x\n", 0o644)
	_, sent, err := c.Sync(ctx)
	if err == nil {
		t.Fatal("the failed pull was not reported")
	}
	if sent.Files != 1 {
		t.Fatalf("a failed pull stopped the send: %+v", sent)
	}
}
