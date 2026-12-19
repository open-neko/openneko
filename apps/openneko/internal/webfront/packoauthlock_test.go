package webfront

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/open-neko/neko/apps/openneko/internal/testpg"
)

func TestAReleasedPackOAuthLockIsFree(t *testing.T) {
	db := testpg.Migrated(t)
	a := &API{DB: db}
	for range 2 {
		release, err := a.lockPackOAuth(t.Context(), "org", "pack", "key")
		if err != nil {
			t.Fatal(err)
		}
		release()
		other, err := pgx.ConnectConfig(t.Context(), db.Config().ConnConfig.Copy())
		if err != nil {
			t.Fatal(err)
		}
		var free bool
		err = other.QueryRow(t.Context(), `select pg_try_advisory_xact_lock(hashtextextended('pack-oauth:org:pack:key', 0))`).Scan(&free)
		_ = other.Close(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !free {
			t.Fatal("the lock is still held after the release")
		}
	}
}

func TestTheScalekitTokenRefreshWaitsForTheLockOfAnotherCopy(t *testing.T) {
	db := testpg.Migrated(t)
	other, err := pgx.ConnectConfig(t.Context(), db.Config().ConnConfig.Copy())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Close(context.Background()) })
	if _, err := other.Exec(t.Context(), `select pg_advisory_lock(hashtextextended('scalekit-credential', 0))`); err != nil {
		t.Fatal(err)
	}
	a := &API{DB: db, SecretsDir: t.TempDir()}
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if _, err := a.scalekitAccessToken(ctx); err == nil {
		t.Fatal("the refresh ran while another copy held the lock")
	}
	if _, err := other.Exec(t.Context(), `select pg_advisory_unlock(hashtextextended('scalekit-credential', 0))`); err != nil {
		t.Fatal(err)
	}
	if _, err := a.scalekitAccessToken(t.Context()); err != nil {
		t.Fatalf("the refresh did not run after the lock was free: %v", err)
	}
}
