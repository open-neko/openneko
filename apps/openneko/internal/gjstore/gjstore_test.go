package gjstore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dosco/graphjin/serv/v3"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/open-neko/neko/apps/openneko/internal/gjhost"
	"github.com/open-neko/neko/apps/openneko/internal/testpg"
)

const firstDoc = `roles:
  - name: user
  - name: admin
sources: []
`

func testStore(t *testing.T) *Store {
	t.Helper()
	url := testpg.Database(t)
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	migration, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "db", "migrations", "0161_graphjin_config_version.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(context.Background(), string(migration)); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "secret-key"), []byte("a-test-secret-key-of-enough-length\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return &Store{DB: pool, Login: Login{URL: url, SealKey: strings.Repeat("ab", 32)},
		JWTSecret: "c2VjcmV0LXNlY3JldC1zZWNyZXQtc2VjcmV0LXNlY3JldA==", ConfigDir: dir, Dir: t.TempDir()}
}

func edit(doc string) func([]byte) ([]byte, error) {
	return func([]byte) ([]byte, error) { return []byte(doc), nil }
}

func TestApplyWritesChecksAndKeepsHistory(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if doc, version, err := s.Read(ctx); err != nil || doc != nil || version != gjhost.NoStoredConfig {
		t.Fatalf("an empty store read as %q, %q, %v", doc, version, err)
	}
	first, err := s.Apply(ctx, Change{Actor: "migration", Reason: "first", Edit: edit(firstDoc)})
	if err != nil || !first.Changed {
		t.Fatalf("first write: %+v, %v", first, err)
	}
	same, err := s.Apply(ctx, Change{Actor: "u1", Reason: "nothing", Edit: edit(firstDoc)})
	if err != nil || same.Changed || same.Version != first.Version {
		t.Fatalf("an edit that changes nothing wrote a version: %+v, %v", same, err)
	}
	if _, err := s.Apply(ctx, Change{Actor: "u1", Reason: "bad", Edit: edit("mode: prod\n")}); err == nil {
		t.Fatal("a document with a fixed setting was written")
	}
	second := strings.Replace(firstDoc, "- name: admin", "- name: admin\n  - name: member", 1)
	if _, err := s.Apply(ctx, Change{Actor: "u1", Reason: "add member", Edit: edit(second)}); err != nil {
		t.Fatal(err)
	}
	doc, _, err := s.Read(ctx)
	if err != nil || string(doc) != second {
		t.Fatalf("the store holds %q, %v", doc, err)
	}
	history, err := s.History(ctx, 10)
	if err != nil || len(history) != 2 || history[0].Reason != "add member" || history[1].Actor != "migration" {
		t.Fatalf("history = %+v, %v", history, err)
	}
	var raw string
	if err := s.DB.QueryRow(ctx, "select document from graphjin_config_version where id = $1", history[0].ID).Scan(&raw); err != nil || !strings.HasPrefix(raw, "enc:v1:") {
		t.Fatalf("the history row is not encrypted: %.20q, %v", raw, err)
	}
	got, previous, err := s.Document(ctx, history[0].ID)
	if err != nil || string(got) != second || string(previous) != firstDoc {
		t.Fatalf("version documents = %q, %q, %v", got, previous, err)
	}
	if _, err := s.Restore(ctx, "u2", history[1].ID); err != nil {
		t.Fatal(err)
	}
	if doc, _, _ := s.Read(ctx); string(doc) != firstDoc {
		t.Fatalf("restore left %q", doc)
	}
	if _, _, err := s.Document(ctx, 99999); !errors.Is(err, ErrNoVersion) {
		t.Fatalf("an unknown version gave %v", err)
	}
}

func TestAFailedReloadPutsTheOldDocumentBack(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, err := s.Apply(ctx, Change{Actor: "migration", Reason: "first", Edit: edit(firstDoc)}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	s.Reloaded = func(context.Context, string, time.Time) error {
		calls++
		if calls == 1 {
			return errors.New("source x did not connect")
		}
		return nil
	}
	_, err := s.Apply(ctx, Change{Actor: "u1", Reason: "break it", Edit: edit(firstDoc + "default_limit: 5\n")})
	if !errors.Is(err, ErrReload) || !strings.Contains(err.Error(), "source x did not connect") {
		t.Fatalf("err = %v", err)
	}
	if doc, _, _ := s.Read(ctx); string(doc) != firstDoc {
		t.Fatalf("the store holds %q after the failed reload", doc)
	}
	if calls != 2 {
		t.Fatalf("the reload wait ran %d times, want 2", calls)
	}
}

func TestTheReloadWaitReadsTheSupervisorState(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	state := func(text string) {
		if err := os.WriteFile(filepath.Join(s.Dir, gjhost.StateFile), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	since := time.Now().Add(-time.Second)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	state(`{"state":"running","since":"` + now + `","config_version":"7"}`)
	if err := s.waitForState(context.Background(), "7", since); err != nil {
		t.Fatal(err)
	}
	state(`{"state":"restarting","reason":"exit status 1: bad source","since":"` + now + `"}`)
	if err := s.waitForState(context.Background(), "8", since); err == nil || !strings.Contains(err.Error(), "bad source") {
		t.Fatalf("a failed start gave %v", err)
	}
	state(`{"state":"restarting","reason":"exit status 1: ` + gjhost.ChangedReason + `","since":"` + now + `"}`)
	ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
	defer cancel()
	if err := s.waitForState(ctx, "8", since); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a restart for the new document must keep the wait going: %v", err)
	}
}

func TestApplyWithReloadWritesAVersionForTheSameDocument(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	first, err := s.Apply(ctx, Change{Actor: "migration", Reason: "first", Edit: edit(firstDoc)})
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.Apply(ctx, Change{Actor: "pack", Reason: "new files", Reload: true, Edit: edit(firstDoc)})
	if err != nil {
		t.Fatal(err)
	}
	if again.Changed || again.Version == first.Version {
		t.Fatalf("reload of the same document: %+v after version %s", again, first.Version)
	}
}

func TestApplyKeepsAChangeThatGraphJinSavedInBetween(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, err := s.Apply(ctx, Change{Actor: "test", Reason: "first", Edit: edit(firstDoc)}); err != nil {
		t.Fatal(err)
	}
	outside := firstDoc + "blocklist:\n  - secret\n"
	calls := 0
	got, err := s.Apply(ctx, Change{Actor: "test", Reason: "second", Edit: func(doc []byte) ([]byte, error) {
		if calls++; calls == 1 {
			if err := serv.WriteStoredConfig(ctx, s.URL, s.SealKey, outside); err != nil {
				return nil, err
			}
		}
		return append(doc, "default_limit: 7\n"...), nil
	}})
	if err != nil || calls != 2 {
		t.Fatalf("calls %d: %v", calls, err)
	}
	doc, version, err := s.Read(ctx)
	if err != nil || version != got.Version || string(doc) != outside+"default_limit: 7\n" {
		t.Fatalf("version %s, want %s: %v\n%s", version, got.Version, err, doc)
	}
}
