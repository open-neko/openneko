package cli

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/open-neko/neko/apps/openneko/internal/statestore"
	"github.com/open-neko/neko/apps/openneko/internal/testpg"
)

func TestLocalStartWaitsForTheDatabaseAndRefusesASharedOne(t *testing.T) {
	t.Setenv(statestore.ModeEnv, "")
	t.Setenv(statestore.AllowLocalEnv, "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	down, err := pgxpool.New(ctx, "postgres://neko:secret@127.0.0.1:1/neko?sslmode=disable&connect_timeout=2")
	if err != nil {
		t.Fatal(err)
	}
	defer down.Close()
	guard := &statestore.LocalGuard{Pool: down, Getenv: func(string) string { return "" }}
	var out strings.Builder
	shared, err := startSharedState(ctx, down, guard, &out)
	if err != nil || shared != nil {
		t.Fatalf("database down at a local start: %v", err)
	}
	if !strings.Contains(out.String(), "did not run") {
		t.Errorf("no note: %q", out.String())
	}

	pool := testpg.Migrated(t)
	if err := statestore.MarkShared(ctx, pool); err != nil {
		t.Fatal(err)
	}
	guard = &statestore.LocalGuard{Pool: pool, Getenv: func(string) string { return "" }}
	if _, err := startSharedState(ctx, pool, guard, io.Discard); !errors.Is(err, statestore.ErrMarkedShared) {
		t.Fatalf("local start on a shared database: %v", err)
	}
}
