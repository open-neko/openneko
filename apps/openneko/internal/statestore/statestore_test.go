package statestore

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/dosco/graphjin/core/v3/fstable"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/open-neko/neko/apps/openneko/internal/config"
	"github.com/open-neko/neko/apps/openneko/internal/secrets"
	"github.com/open-neko/neko/apps/openneko/internal/testpg"
)

const migration = "0184_state_store.sql"

func fakeBucket(t *testing.T) fstable.Backend {
	t.Helper()
	b, err := fstable.NewLocal(fstable.LocalConfig{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func secondPool(t *testing.T, p *pgxpool.Pool) *pgxpool.Pool {
	t.Helper()
	other, err := pgxpool.NewWithConfig(context.Background(), p.Config())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(other.Close)
	return other
}

func writeFile(t *testing.T, root, rel, body string, mode os.FileMode) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, root, rel string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func providerNamed(s secrets.Store) bool { return s["signin"]["PROVIDER"] != "" }

func setValue(b secrets.Backend, dir, section, key, value string) error {
	return secrets.ChangeVia(b, dir, func(s secrets.Store) (secrets.Store, error) { return secrets.Set(s, section, key, value) })
}

func TestStateSurvivesANewInstance(t *testing.T) {
	t.Setenv(config.SecretKeyEnv, "test-install-key")
	pool := testpg.Pool(t, migration)
	ctx := context.Background()
	bucket := fakeBucket(t)

	dirA, rootA := t.TempDir(), t.TempDir()
	a := &Folders{Pool: pool, Store: bucket, List: []Folder{{Name: "agents", Root: rootA}}}
	if err := setValue(&PGSecrets{Pool: pool}, dirA, "channel.slack", "SLACK_BOT_TOKEN", "planted-slack-token"); err != nil {
		t.Fatal(err)
	}
	writeFile(t, rootA, "org/skills/report/SKILL.md", "# Report\n", 0o644)
	writeFile(t, rootA, "org/skills/report/run.sh", "#!/bin/sh\necho ok\n", 0o755)
	writeFile(t, rootA, "org/memory/notes.md", "The plant opens at 6.\n", 0o644)
	if sent, err := a.Push(ctx); err != nil || sent.Files != 3 {
		t.Fatalf("push: %+v %v", sent, err)
	}

	dirB, rootB := t.TempDir(), t.TempDir()
	b := &Folders{Pool: secondPool(t, pool), Store: bucket, List: []Folder{{Name: "agents", Root: rootB}}}
	if got, err := b.Pull(ctx); err != nil || got.Files != 3 {
		t.Fatalf("pull: %+v %v", got, err)
	}
	if body := readFile(t, rootB, "org/memory/notes.md"); body != "The plant opens at 6.\n" {
		t.Fatalf("the new instance reads %q", body)
	}
	if info, err := os.Stat(filepath.Join(rootB, "org/skills/report/run.sh")); err != nil || info.Mode().Perm()&0o100 == 0 {
		t.Fatalf("the script lost its run right: %v %v", info, err)
	}
	store, err := secrets.ReadVia(&PGSecrets{Pool: pool}, dirB)
	if err != nil || store["channel.slack"]["SLACK_BOT_TOKEN"] != "planted-slack-token" {
		t.Fatalf("the new instance reads %v %v", store, err)
	}

	if err := os.Remove(filepath.Join(rootA, "org/memory/notes.md")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, rootB, "org/skills/report/SKILL.md", "# Report v2\n", 0o644)
	if _, _, err := a.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(rootB, "org/memory/notes.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the removed file is still on the other instance: %v", err)
	}
	if body := readFile(t, rootA, "org/skills/report/SKILL.md"); body != "# Report v2\n" {
		t.Fatalf("the first instance did not get the change: %q", body)
	}
}

func TestTwoWritersKeepEverySecret(t *testing.T) {
	t.Setenv(config.SecretKeyEnv, "test-install-key")
	pool := testpg.Pool(t, migration)
	writers := []*PGSecrets{{Pool: pool}, {Pool: secondPool(t, pool)}}
	const each = 15
	var wg sync.WaitGroup
	errs := make(chan error, len(writers)*each)
	for w, b := range writers {
		dir := t.TempDir()
		wg.Go(func() {
			for i := range each {
				errs <- setValue(b, dir, "pack.demo", fmt.Sprintf("KEY_%d_%d", w, i), "value")
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	store, err := secrets.ReadVia(writers[0], t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if n := len(store["pack.demo"]); n != len(writers)*each {
		t.Fatalf("the store holds %d of %d values", n, len(writers)*each)
	}
}

func TestTheDatabaseHoldsTheSecretsSealed(t *testing.T) {
	t.Setenv(config.SecretKeyEnv, "test-install-key")
	pool := testpg.Pool(t, migration)
	if err := setValue(&PGSecrets{Pool: pool}, t.TempDir(), "signin.google", "CLIENT_SECRET", "planted-client-secret"); err != nil {
		t.Fatal(err)
	}
	var body string
	if err := pool.QueryRow(context.Background(), `select body from state_secret`).Scan(&body); err != nil {
		t.Fatal(err)
	}
	if !config.IsEncrypted(body) || strings.Contains(body, "planted-client-secret") || strings.Contains(body, "signin.google") {
		t.Fatalf("the row is not sealed: %.80s", body)
	}
	t.Setenv(config.SecretKeyEnv, "another-key")
	if _, err := secrets.ReadVia(&PGSecrets{Pool: pool}, t.TempDir()); err == nil {
		t.Fatal("another key read the sealed settings")
	}
}

func TestCopyMovesALocalInstallIntoTheSharedStores(t *testing.T) {
	t.Setenv(config.SecretKeyEnv, "test-install-key")
	pool := testpg.Pool(t, migration)
	ctx := context.Background()
	bucket := fakeBucket(t)
	dir, root := t.TempDir(), t.TempDir()
	if err := setValue(secrets.FileBackend{}, dir, "webpush", "VAPID_PRIVATE_KEY", "planted-vapid"); err != nil {
		t.Fatal(err)
	}
	writeFile(t, root, "org/uploads/report.csv", "a,b\n1,2\n", 0o644)
	shared := &Shared{Secrets: &PGSecrets{Pool: pool}, Folders: &Folders{Pool: pool, Store: bucket, List: []Folder{{Name: "agents", Root: root}}}}
	copied, err := shared.CopyLocal(ctx, dir, CopyOptions{SignInWorks: providerNamed})
	if err != nil || copied.Values != 1 || copied.Folders["agents"].Files != 1 {
		t.Fatalf("copy: %+v %v", copied, err)
	}
	if _, err := shared.CopyLocal(ctx, dir, CopyOptions{}); err == nil || !strings.Contains(err.Error(), "no sign-in check") {
		t.Fatalf("a copy with no sign-in check: %v", err)
	}
	if _, err := shared.CopyLocal(ctx, dir, CopyOptions{SignInWorks: providerNamed}); !errors.Is(err, ErrNotEmpty) {
		t.Fatalf("a second copy wrote over the shared stores: %v", err)
	}
	fresh := t.TempDir()
	b := &Folders{Pool: pool, Store: bucket, List: []Folder{{Name: "agents", Root: fresh}}}
	if _, err := b.Pull(ctx); err != nil {
		t.Fatal(err)
	}
	if body := readFile(t, fresh, "org/uploads/report.csv"); body != "a,b\n1,2\n" {
		t.Fatalf("the upload reads %q", body)
	}
	store, err := secrets.ReadVia(&PGSecrets{Pool: pool}, t.TempDir())
	if err != nil || store["webpush"]["VAPID_PRIVATE_KEY"] != "planted-vapid" {
		t.Fatalf("the copied settings read %v %v", store, err)
	}
}

func TestTheLaptopDefaultKeepsTheLocalFileAndOpensNothing(t *testing.T) {
	t.Setenv(ModeEnv, "")
	t.Setenv(BucketEnv, "s3://planted-bucket/state")
	c, err := FromEnv(os.Getenv)
	if err != nil || c.Shared {
		t.Fatalf("the default is not local: %+v %v", c, err)
	}
	shared, err := Open(context.Background(), c, nil, []Folder{{Name: "agents", Root: t.TempDir()}})
	if err != nil || shared != nil {
		t.Fatalf("the local mode opened a shared store: %v %v", shared, err)
	}
	if _, ok := secrets.Current().(secrets.FileBackend); !ok {
		t.Fatalf("the default secrets backend is %T", secrets.Current())
	}
	dir := t.TempDir()
	t.Setenv(config.SecretKeyEnv, "test-install-key")
	if err := secrets.Change(dir, func(s secrets.Store) (secrets.Store, error) {
		return secrets.Set(s, "channel.slack", "SLACK_BOT_TOKEN", "x")
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, secrets.StoreFilename)); err != nil {
		t.Fatalf("the change did not go to secrets.json: %v", err)
	}
}

func TestSharedModeNeedsABucketAndAKnownKey(t *testing.T) {
	t.Setenv(ModeEnv, "shared")
	t.Setenv(BucketEnv, "")
	if _, err := FromEnv(os.Getenv); err == nil || !strings.Contains(err.Error(), BucketEnv) {
		t.Fatalf("shared mode with no bucket: %v", err)
	}
	t.Setenv(config.SecretKeyEnv, "")
	if err := CheckKey(t.TempDir()); err == nil {
		t.Fatal("shared mode started with no secret key")
	}
}
