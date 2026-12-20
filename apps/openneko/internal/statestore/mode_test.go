package statestore

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/open-neko/neko/apps/openneko/internal/config"
	"github.com/open-neko/neko/apps/openneko/internal/testpg"
)

func TestALocalStartRefusesAnInstallThatTheDatabaseMarksShared(t *testing.T) {
	pool := testpg.Pool(t, migration, "0185_install_state.sql")
	ctx := context.Background()
	env := map[string]string{}
	getenv := func(k string) string { return env[k] }
	if err := CheckLocal(ctx, pool, getenv); err != nil {
		t.Fatalf("a laptop database with no mark: %v", err)
	}
	if err := MarkShared(ctx, pool); err != nil {
		t.Fatal(err)
	}
	err := CheckLocal(ctx, pool, getenv)
	if err == nil || !strings.Contains(err.Error(), ModeEnv+"=shared") {
		t.Fatalf("the switch went away: got %v", err)
	}
	env[AllowLocalEnv] = "true"
	if err := CheckLocal(ctx, pool, getenv); err != nil {
		t.Fatalf("the override: %v", err)
	}
}

func TestSharedStartRefusesSettingsThatTheKeyCannotOpen(t *testing.T) {
	pool := testpg.Pool(t, migration)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv(config.SecretKeyEnv, "first-key")
	p := &PGSecrets{Pool: pool}
	if err := p.Check(); err != nil {
		t.Fatalf("no saved settings yet: %v", err)
	}
	if err := setValue(p, "", "channel.slack", "SLACK_BOT_TOKEN", "planted-token"); err != nil {
		t.Fatal(err)
	}
	if err := p.Check(); err != nil {
		t.Fatalf("the right key: %v", err)
	}
	t.Setenv(config.SecretKeyEnv, "other-key")
	err := p.Check()
	if err == nil || !strings.Contains(err.Error(), "does not start") {
		t.Fatalf("a wrong key: got %v", err)
	}
	if strings.Contains(err.Error(), "planted-token") {
		t.Fatal("the error names a secret")
	}
}

func TestLocalGuardRunsOneCheckAndStopsAtItsTimeout(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var accepted atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			accepted.Add(1)
			defer c.Close()
		}
	}()
	pool, err := pgxpool.New(context.Background(), "postgres://neko:secret@"+ln.Addr().String()+"/neko?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	g := &LocalGuard{Pool: pool, Getenv: func(string) string { return "" }}
	start := time.Now()
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := g.Check(context.Background()); err == nil || errors.Is(err, ErrMarkedShared) {
				t.Errorf("a database that does not answer: %v", err)
			}
		}()
	}
	wg.Wait()
	if elapsed := time.Since(start); elapsed > localCheckTimeout+2*time.Second {
		t.Errorf("ten checks took %v", elapsed)
	}
	if n := accepted.Load(); n != 1 {
		t.Errorf("%d connections, want one check at a time", n)
	}
}
