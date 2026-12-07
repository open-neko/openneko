// Package gjstoretest gives a test a GraphJin store on the test Postgres.
package gjstoretest

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/open-neko/neko/apps/openneko/assets"
	"github.com/open-neko/neko/apps/openneko/internal/gjstore"
	"github.com/open-neko/neko/apps/openneko/internal/testpg"
)

// JWTSecret is the token secret of each test store.
const JWTSecret = "c2VjcmV0LXNlY3JldC1zZWNyZXQtc2VjcmV0LXNlY3JldA=="

// New returns a store in a database of its own. It holds doc when doc is
// not empty. No GraphJin runs, so a change does not wait for a reload.
func New(t *testing.T, doc string) *gjstore.Store {
	t.Helper()
	return open(t, doc, nil)
}

// Unchecked is New for a document that is only a part of a configuration:
// the store takes any YAML.
func Unchecked(t *testing.T, doc string) *gjstore.Store {
	t.Helper()
	return open(t, doc, func([]byte) error { return nil })
}

func open(t *testing.T, doc string, loads func([]byte) error) *gjstore.Store {
	t.Helper()
	ctx := context.Background()
	url := testpg.Database(t)
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	migration, err := assets.MigrationsFS.ReadFile("migrations/0161_graphjin_config_version.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, string(migration)); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "secret-key"), []byte("a-test-secret-key-of-enough-length\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &gjstore.Store{DB: pool, Login: gjstore.Login{URL: url, SealKey: strings.Repeat("ab", 32)},
		JWTSecret: JWTSecret, ConfigDir: dir, Dir: t.TempDir(), Loads: loads}
	if doc != "" {
		if _, err := s.Apply(ctx, gjstore.Change{Actor: "test", Reason: "first", Edit: func([]byte) ([]byte, error) { return []byte(doc), nil }}); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

// Document is the document that s holds.
func Document(t *testing.T, s *gjstore.Store) string {
	t.Helper()
	doc, _, err := s.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return string(doc)
}
