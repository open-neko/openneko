// Package testpg gives tests a fresh Postgres schema.
package testpg

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/open-neko/neko/apps/openneko/assets"
)

// URL returns OPENNEKO_TEST_DATABASE_URL. When it is unset, the test skips,
// or fails when OPENNEKO_TEST_REQUIRE_DB=1.
func URL(t testing.TB) string {
	t.Helper()
	url := os.Getenv("OPENNEKO_TEST_DATABASE_URL")
	if url == "" {
		if os.Getenv("OPENNEKO_TEST_REQUIRE_DB") == "1" {
			t.Fatal("OPENNEKO_TEST_REQUIRE_DB=1 and OPENNEKO_TEST_DATABASE_URL is unset")
		}
		t.Skip("set OPENNEKO_TEST_DATABASE_URL to a Postgres database")
	}
	return url
}

// Pool returns a pool on a new schema with the given embedded migrations
// applied. It skips the test when OPENNEKO_TEST_DATABASE_URL is unset.
func Pool(t testing.TB, migrations ...string) *pgxpool.Pool {
	t.Helper()
	return pool(t, false, migrations)
}

// migratedSchema applies every embedded migration to a new schema of the
// test database. The public schema stays on the search path for the vector
// type.
func migratedSchema(t testing.TB) *pgxpool.Pool {
	t.Helper()
	names, _, err := migrationNames()
	if err != nil {
		t.Fatal(err)
	}
	return pool(t, true, names)
}

func pool(t testing.TB, public bool, migrations []string) *pgxpool.Pool {
	t.Helper()
	url := URL(t)
	ctx := context.Background()
	schema := fmt.Sprintf("test_%d", time.Now().UnixNano())
	admin, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, "create schema "+schema); err != nil {
		t.Fatal(err)
	}
	if public {
		// Created inside the test schema, the extension would go when that
		// schema is dropped, under the tests of other packages.
		if err := publicVector(ctx, admin); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		admin.Exec(context.Background(), "drop schema "+schema+" cascade") //nolint:errcheck
		admin.Close()
	})
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	if public {
		cfg.ConnConfig.RuntimeParams["search_path"] = schema + ", public"
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	for _, m := range migrations {
		ddl, err := assets.MigrationsFS.ReadFile("migrations/" + m)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, string(ddl)); err != nil {
			t.Fatal(err)
		}
	}
	return pool
}

func publicVector(ctx context.Context, admin *pgxpool.Pool) error {
	tx, err := admin.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtext('testpg-vector'))`); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `create extension if not exists vector schema public`); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Database makes a new database on the test server and returns its URL. A
// test that needs GraphJin's store takes one, because the store has one
// fixed schema in a database.
func Database(t testing.TB) string {
	t.Helper()
	base := URL(t)
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("test_db_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "create database "+name); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "drop database if exists "+name+" with (force)")
		admin.Close()
	})
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	return u.String()
}
