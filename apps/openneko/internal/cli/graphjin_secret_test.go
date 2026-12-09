package cli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/open-neko/neko/apps/openneko/assets"
	"github.com/open-neko/neko/apps/openneko/internal/db"
	"github.com/open-neko/neko/apps/openneko/internal/gjconfig"
	"github.com/open-neko/neko/apps/openneko/internal/gjhost"
	"github.com/open-neko/neko/apps/openneko/internal/gjstore"
	"github.com/open-neko/neko/apps/openneko/internal/testpg"
)

// storeTestDatabase makes a migrated database and a config folder with a
// secret-key, and sets up the serve roles.
func storeTestDatabase(t *testing.T) (context.Context, db.ConnConfig, *pgx.Conn, string) {
	t.Helper()
	url := testpg.URL(t)
	ctx := context.Background()
	base, err := pgx.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("gj_secret_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "create database "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		admin.Exec(context.Background(), "drop database "+name+" with (force)") //nolint:errcheck
		admin.Close(context.Background())
	})
	conn := db.ConnConfig{Host: base.Host, Port: int(base.Port), User: base.User, Password: base.Password, Database: name, SSLMode: "disable"}
	mig, err := pgx.Connect(ctx, conn.DSN())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (&db.Migrator{FS: assets.MigrationsFS, Dir: "migrations"}).Apply(ctx, mig, func(string, ...any) {}); err != nil {
		t.Fatal(err)
	}

	configDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(configDir, "secret-key"), []byte("test-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := serveCredentials(ctx, conn, configDir); err != nil {
		t.Fatal(err)
	}
	return ctx, conn, mig, configDir
}

const fileConfig = `app_name: OpenNeko Customer Data
mode: agentic
production: true
auth:
  type: jwt
  jwt:
    secret: "old-secret-on-disk"
secrets:
  keystore:
    key: "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="
roles:
  - name: user
  - name: member
  - name: service
  - name: admin
system:
  capabilities:
    config.read: true
sources: []
`

func TestTheStartStepMovesAConfigFileIntoTheStore(t *testing.T) {
	ctx, conn, mig, configDir := storeTestDatabase(t)
	defer mig.Close(ctx)
	dir := t.TempDir()
	gj := filepath.Join(dir, "agentic.yml")
	if err := os.WriteFile(gj, []byte(fileConfig), 0o640); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := prepareGraphjinStore(ctx, &out, conn, configDir, gj, ""); err != nil {
		t.Fatal(err)
	}
	var orgID string
	if err := mig.QueryRow(ctx, "select id::text from organization").Scan(&orgID); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "written to the store from "+gj) {
		t.Fatalf("output: %s", out.String())
	}
	pool, err := pgxpool.New(ctx, conn.DSN())
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	store, err := gjstore.Open(ctx, pool, conn, configDir, dir, orgID)
	if err != nil {
		t.Fatal(err)
	}
	doc, version, err := store.Read(ctx)
	if err != nil || version == gjhost.NoStoredConfig {
		t.Fatalf("the store is empty: %v", err)
	}
	for _, gone := range []string{"old-secret-on-disk", "keystore", "mode:", "production:"} {
		if strings.Contains(string(doc), gone) {
			t.Errorf("the document holds %q:\n%s", gone, doc)
		}
	}
	if !strings.Contains(string(doc), "config.read") {
		t.Errorf("the document lost the system block:\n%s", doc)
	}
	history, err := store.History(ctx, 5)
	if err != nil || len(history) != 1 || history[0].Actor != "migration" {
		t.Fatalf("history = %+v, %v", history, err)
	}

	stale := filepath.Join(filepath.Dir(gj), ".openneko-graphjin-supervisor.sh")
	if err := os.WriteFile(stale, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := prepareGraphjinStore(ctx, &out, conn, configDir, gj, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("the shell supervisor copy of an old release is still there: %v", err)
	}
	var n int
	if err := mig.QueryRow(ctx, "select count(*) from organization").Scan(&n); err != nil || n != 1 {
		t.Fatalf("organizations: %d %v", n, err)
	}
	if again, _ := store.History(ctx, 5); len(again) != len(history) && out.Len() == 0 {
		t.Fatalf("a second start wrote a version without a note: %+v", again)
	}
	before, _ := store.History(ctx, 9)
	out.Reset()
	if err := prepareGraphjinStore(ctx, &out, conn, configDir, gj, ""); err != nil {
		t.Fatal(err)
	}
	if after, _ := store.History(ctx, 9); len(after) != len(before) || out.Len() != 0 {
		t.Fatalf("a third start changed something: %q", out.String())
	}

	// An earlier release ran again and changed the file.
	if err := os.WriteFile(gj, []byte(strings.Replace(fileConfig, "  - name: admin\n", "  - name: admin\n  - name: support\n", 1)), 0o640); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := prepareGraphjinStore(ctx, &out, conn, configDir, gj, ""); err != nil {
		t.Fatal(err)
	}
	doc, _, err = store.Read(ctx)
	if err != nil || !strings.Contains(string(doc), "name: support") || !strings.Contains(out.String(), "differs from the stored DeepORG configuration") {
		t.Fatalf("the changed file is not the new version: %v, %q\n%s", err, out.String(), doc)
	}
	if after, _ := store.History(ctx, 9); len(after) != len(before)+1 || after[0].Actor != "migration" {
		t.Fatalf("history after the changed file: %+v", after)
	}
}

func TestTheStartStepSeedsANewInstall(t *testing.T) {
	ctx, conn, mig, configDir := storeTestDatabase(t)
	defer mig.Close(ctx)
	gj := filepath.Join(t.TempDir(), "graphjin", "agentic.yml")
	if err := prepareGraphjinStore(ctx, &bytes.Buffer{}, conn, configDir, gj, ""); err == nil {
		t.Fatal("an empty store with no seed must fail")
	}
	seed := filepath.Join("..", "..", "..", "..", "db", "graphjin", "customer.sources.example.yml")
	var out bytes.Buffer
	if err := prepareGraphjinStore(ctx, &out, conn, configDir, gj, seed); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "written to the store from "+seed) {
		t.Fatalf("output: %s", out.String())
	}
	if _, err := os.Stat(gj); !os.IsNotExist(err) {
		t.Fatalf("the start step wrote a config file: %v", err)
	}
}

func TestGraphjinSigningSecretMatchesTheWorker(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "secret-key"), []byte("test-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := gjconfig.SigningSecretB64(dir, "11111111-2222-4333-8444-555555555555")
	if err != nil {
		t.Fatal(err)
	}
	if want := "ibno238bJn61Spt+F4HgTaSuQgtchJjpDNJgQzGH+qM="; got != want {
		t.Fatalf("got %s, want %s (graphjinSigningSecretB64 in packages/llm)", got, want)
	}
}
