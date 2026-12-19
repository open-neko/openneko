package statestore

import (
	"context"
	"testing"

	"github.com/open-neko/neko/apps/openneko/internal/config"
	"github.com/open-neko/neko/apps/openneko/internal/secrets"
	"github.com/open-neko/neko/apps/openneko/internal/testpg"
)

func TestReplaceWritesOverTheSharedStoresWhole(t *testing.T) {
	t.Setenv(config.SecretKeyEnv, "test-install-key")
	pool := testpg.Pool(t, migration)
	ctx := context.Background()
	bucket := fakeBucket(t)
	oldRoot := t.TempDir()
	writeFile(t, oldRoot, "org/memory/old.md", "old\n", 0o644)
	if _, err := (&Folders{Pool: pool, Store: bucket, List: []Folder{{Name: "agents", Root: oldRoot}}}).Push(ctx); err != nil {
		t.Fatal(err)
	}
	if err := setValue(&PGSecrets{Pool: pool}, t.TempDir(), "channel.old", "TOKEN", "old-token"); err != nil {
		t.Fatal(err)
	}

	dir, root := t.TempDir(), t.TempDir()
	if err := setValue(secrets.FileBackend{}, dir, "channel.new", "TOKEN", "new-token"); err != nil {
		t.Fatal(err)
	}
	writeFile(t, root, "org/memory/new.md", "new\n", 0o644)
	shared := &Shared{Secrets: &PGSecrets{Pool: pool}, Folders: &Folders{Pool: pool, Store: bucket, List: []Folder{{Name: "agents", Root: root}}}}
	if _, err := shared.CopyLocal(ctx, dir, true); err != nil {
		t.Fatal(err)
	}
	var paths []string
	rows, err := pool.Query(ctx, `select path from state_file where folder = 'agents' and not deleted order by path`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var p string
		_ = rows.Scan(&p)
		paths = append(paths, p)
	}
	if len(paths) != 1 || paths[0] != "org/memory/new.md" {
		t.Fatalf("the replace merged the file lists: %v", paths)
	}
	store, err := secrets.ReadVia(&PGSecrets{Pool: pool}, t.TempDir())
	if err != nil || store["channel.new"]["TOKEN"] != "new-token" || store["channel.old"] != nil {
		t.Fatalf("the settings after the replace: %v %v", store, err)
	}

	t.Setenv(config.SecretKeyEnv, "another-key")
	writeFile(t, root, "org/memory/late.md", "late\n", 0o644)
	if _, err := shared.CopyLocal(ctx, dir, true); err == nil {
		t.Fatal("a replace with a key that cannot open the saved settings went on")
	}
	var n int
	if err := pool.QueryRow(ctx, `select count(*) from state_file where path = 'org/memory/late.md'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("the refused replace wrote %d file rows: %v", n, err)
	}
}
