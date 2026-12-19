package statestore

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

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
	var oldSeq int64
	if err := pool.QueryRow(ctx, `select seq from state_file where path = 'org/memory/old.md'`).Scan(&oldSeq); err != nil {
		t.Fatal(err)
	}

	dir, root := t.TempDir(), t.TempDir()
	if err := setValue(secrets.FileBackend{}, dir, "channel.new", "TOKEN", "new-token"); err != nil {
		t.Fatal(err)
	}
	if err := setValue(secrets.FileBackend{}, dir, "signin", "CHANGED_AT", "2020-01-01T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	writeFile(t, root, "org/memory/new.md", "new\n", 0o644)
	shared := &Shared{Secrets: &PGSecrets{Pool: pool}, Folders: &Folders{Pool: pool, Store: bucket, List: []Folder{{Name: "agents", Root: root}}}}
	if _, err := shared.CopyLocal(ctx, dir, CopyOptions{SignInWorks: providerNamed, Replace: true}); err != nil {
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
	var removedSeq int64
	if err := pool.QueryRow(ctx, `select seq from state_file where path = 'org/memory/old.md' and deleted`).Scan(&removedSeq); err != nil {
		t.Fatalf("the replace did not mark the old file as removed: %v", err)
	}
	if removedSeq <= oldSeq {
		t.Fatalf("the removed file kept its old number %d", removedSeq)
	}
	store, err := secrets.ReadVia(&PGSecrets{Pool: pool}, t.TempDir())
	if err != nil || store["channel.new"]["TOKEN"] != "new-token" || store["channel.old"] != nil {
		t.Fatalf("the settings after the replace: %v %v", store, err)
	}
	if stamp := store["signin"]["CHANGED_AT"]; stamp == "" || stamp == "2020-01-01T00:00:00Z" {
		t.Fatalf("the sign-in stamp after the replace: %q", stamp)
	}

	t.Setenv(config.SecretKeyEnv, "another-key")
	writeFile(t, root, "org/memory/late.md", "late\n", 0o644)
	if _, err := shared.CopyLocal(ctx, dir, CopyOptions{SignInWorks: providerNamed, Replace: true}); err == nil {
		t.Fatal("a replace with a key that cannot open the saved settings went on")
	}
	var n int
	if err := pool.QueryRow(ctx, `select count(*) from state_file where path = 'org/memory/late.md'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("the refused replace wrote %d file rows: %v", n, err)
	}
}

func TestReplaceFromAnInstallWithNoSettingsNeedsTheFlag(t *testing.T) {
	t.Setenv(config.SecretKeyEnv, "test-install-key")
	pool := testpg.Pool(t, migration)
	ctx := context.Background()
	if err := setValue(&PGSecrets{Pool: pool}, t.TempDir(), "signin", "PROVIDER", "google"); err != nil {
		t.Fatal(err)
	}
	shared := &Shared{Secrets: &PGSecrets{Pool: pool}, Folders: &Folders{Pool: pool, Store: fakeBucket(t), List: []Folder{{Name: "agents", Root: t.TempDir()}}}}
	if _, err := shared.CopyLocal(ctx, t.TempDir(), CopyOptions{SignInWorks: providerNamed, Replace: true}); !errors.Is(err, ErrNoLocalSettings) {
		t.Fatalf("a replace with no local settings: %v", err)
	}
	store, err := secrets.ReadVia(&PGSecrets{Pool: pool}, t.TempDir())
	if err != nil || store["signin"]["PROVIDER"] != "google" {
		t.Fatalf("the refused replace changed the settings: %v %v", store, err)
	}
	if _, err := shared.CopyLocal(ctx, t.TempDir(), CopyOptions{SignInWorks: providerNamed, Replace: true, EmptySettings: true, SignInOff: true}); err != nil {
		t.Fatal(err)
	}
	if store, err := secrets.ReadVia(&PGSecrets{Pool: pool}, t.TempDir()); err != nil || len(store) != 0 {
		t.Fatalf("the replace with the flag: %v %v", store, err)
	}
}

func TestReplaceRefusesToTurnSignInOff(t *testing.T) {
	t.Setenv(config.SecretKeyEnv, "test-install-key")
	pool := testpg.Pool(t, migration)
	ctx := context.Background()
	if err := setValue(&PGSecrets{Pool: pool}, t.TempDir(), "signin", "PROVIDER", "magic-link"); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := setValue(secrets.FileBackend{}, dir, "channel.new", "TOKEN", "new-token"); err != nil {
		t.Fatal(err)
	}
	shared := &Shared{Secrets: &PGSecrets{Pool: pool}, Folders: &Folders{Pool: pool, Store: fakeBucket(t), List: []Folder{{Name: "agents", Root: t.TempDir()}}}}
	var plan []string
	if _, err := shared.CopyLocal(ctx, dir, CopyOptions{SignInWorks: providerNamed, Replace: true, Report: func(l string) { plan = append(plan, l) }}); !errors.Is(err, ErrSignInOff) {
		t.Fatalf("a replace that turns sign-in off: %v", err)
	}
	if len(plan) != 0 {
		t.Fatalf("a refused replace printed a plan: %v", plan)
	}
	if store, err := secrets.ReadVia(&PGSecrets{Pool: pool}, t.TempDir()); err != nil || store["signin"]["PROVIDER"] != "magic-link" {
		t.Fatalf("the refused replace changed the settings: %v %v", store, err)
	}
	if _, err := shared.CopyLocal(ctx, dir, CopyOptions{SignInWorks: providerNamed, Replace: true, SignInOff: true, Report: func(l string) { plan = append(plan, l) }}); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(plan, func(l string) bool {
		return strings.Contains(l, "Sign-in goes off") && strings.Contains(l, "setup key")
	}) {
		t.Fatalf("the plan did not say that sign-in goes off: %v", plan)
	}
}

func TestAcceptEmptyEndsTheLockOfEmptySettings(t *testing.T) {
	t.Setenv(config.SecretKeyEnv, "test-install-key")
	pool := testpg.Pool(t, migration)
	ctx := context.Background()
	store := &PGSecrets{Pool: pool}
	if err := setValue(store, t.TempDir(), "signin", "PROVIDER", "magic-link"); err != nil {
		t.Fatal(err)
	}
	if err := store.AcceptEmpty(t.TempDir(), time.Now()); !errors.Is(err, ErrSettingsNotEmpty) {
		t.Fatalf("accept-empty on saved settings: %v", err)
	}
	if err := secrets.ChangeVia(store, t.TempDir(), func(secrets.Store) (secrets.Store, error) { return secrets.Store{}, nil }); err != nil {
		t.Fatal(err)
	}
	var version int64
	if err := pool.QueryRow(ctx, `select version from state_secret where name = 'secrets'`).Scan(&version); err != nil || version == 0 {
		t.Fatalf("version %d %v", version, err)
	}
	if err := store.AcceptEmpty(t.TempDir(), time.Now()); err != nil {
		t.Fatal(err)
	}
	got, err := secrets.ReadVia(store, t.TempDir())
	if err != nil || len(got) != 1 || got["signin"]["CLEARED_AT"] == "" || got["signin"]["CHANGED_AT"] == "" || got["signin"]["PROVIDER"] != "" {
		t.Fatalf("after accept-empty: %v %v", got, err)
	}
}

func TestReplaceRefusesASignInThatDoesNotWork(t *testing.T) {
	t.Setenv(config.SecretKeyEnv, "test-install-key")
	pool := testpg.Pool(t, migration)
	ctx := context.Background()
	if err := setValue(&PGSecrets{Pool: pool}, t.TempDir(), "signin", "PROVIDER", "scalekit"); err != nil {
		t.Fatal(err)
	}
	if err := setValue(&PGSecrets{Pool: pool}, t.TempDir(), "signin.scalekit", "SCALEKIT_CLIENT_SECRET", "sec"); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := setValue(secrets.FileBackend{}, dir, "signin", "PROVIDER", "scalekit"); err != nil {
		t.Fatal(err)
	}
	works := func(s secrets.Store) bool { return s["signin.scalekit"]["SCALEKIT_CLIENT_SECRET"] != "" }
	shared := &Shared{Secrets: &PGSecrets{Pool: pool}, Folders: &Folders{Pool: pool, Store: fakeBucket(t), List: []Folder{{Name: "agents", Root: t.TempDir()}}}}
	if _, err := shared.CopyLocal(ctx, dir, CopyOptions{Replace: true, SignInWorks: works}); !errors.Is(err, ErrSignInOff) {
		t.Fatalf("a replace with a named sign-in that does not work: %v", err)
	}
}
