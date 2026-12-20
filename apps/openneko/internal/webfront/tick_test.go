package webfront

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/open-neko/neko/apps/openneko/internal/jobs"
	"github.com/open-neko/neko/apps/openneko/internal/testpg"
)

func TestSchedulerMode(t *testing.T) {
	for value, want := range map[string]string{"": "internal", "internal": "internal", " External ": "external"} {
		t.Setenv(SchedulerEnv, value)
		if got, err := SchedulerMode(); err != nil || got != want {
			t.Errorf("%q = %q, %v; want %q", value, got, err, want)
		}
	}
	t.Setenv(SchedulerEnv, "cron")
	if _, err := SchedulerMode(); err == nil {
		t.Error("an unknown scheduler mode passed")
	}
}

func TestTickRunsEachDueThingOnce(t *testing.T) {
	ctx := context.Background()
	db := testpg.Migrated(t)
	seedOrg(t, db)
	var schema string
	if err := db.QueryRow(ctx, `select current_schema()`).Scan(&schema); err != nil {
		t.Fatal(err)
	}
	var cron atomic.Int32
	q := &jobs.Queue{Pool: db, Schema: schema + "_river", BossSchema: schema + "_boss", Logf: t.Logf, External: true,
		CronSweep: func(context.Context) error { cron.Add(1); return nil }}
	t.Cleanup(func() { db.Exec(context.Background(), "drop schema if exists "+q.Schema+" cascade") }) //nolint:errcheck
	if err := q.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	const thread = "61000000-0000-4000-8000-000000000011"
	seed(t, db, `insert into work_thread (id, org_id) values ($1, 'org')`, thread)
	seed(t, db, `insert into work_run (id, org_id, thread_id, backend, status, created_at, updated_at)
		values ('63000000-0000-4000-8000-000000000011', 'org', $1, 'test', 'running', now() - interval '2 hours', now() - interval '2 hours')`, thread)

	a := &API{DB: db}
	f := newFront(t)
	f.Wake = &Wake{Token: "tick-secret", Queue: q, Sweep: a.TickSweeps, MaxSeconds: TickMaxSeconds}
	call := func(target, auth string) (int, wakeReply) {
		r := httptest.NewRequest(http.MethodPost, target, nil)
		if auth != "" {
			r.Header.Set("Authorization", auth)
		}
		w := httptest.NewRecorder()
		f.ServeHTTP(w, r)
		var reply wakeReply
		if w.Code == http.StatusOK {
			if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
				t.Error(err)
			}
		}
		return w.Code, reply
	}

	for _, auth := range []string{"", "Bearer wrong", "tick-secret", "Bearer tick-secret2"} {
		if code, _ := call(TickPath, auth); code != http.StatusUnauthorized {
			t.Errorf("a tick with %q answered %d, want 401", auth, code)
		}
	}
	if code, _ := call(TickPath+"?max_seconds="+strconv.Itoa(TickMaxSeconds+1), "Bearer tick-secret"); code != http.StatusBadRequest {
		t.Errorf("a tick above the limit answered %d, want 400", code)
	}
	var status string
	if err := db.QueryRow(ctx, `select status from work_run where id = '63000000-0000-4000-8000-000000000011'`).Scan(&status); err != nil || status != "running" {
		t.Fatalf("a refused tick changed the run: %q, %v", status, err)
	}
	if cron.Load() != 0 {
		t.Fatal("a refused tick ran a job")
	}

	var wg sync.WaitGroup
	replies := make([]wakeReply, 2)
	codes := make([]int, 2)
	for i := range replies {
		wg.Go(func() { codes[i], replies[i] = call(TickPath+"?max_seconds=30", "Bearer tick-secret") })
	}
	wg.Wait()
	stale := 0
	for i, reply := range replies {
		if codes[i] != http.StatusOK || reply.Sweep == nil {
			t.Fatalf("tick %d answered %d %+v", i, codes[i], reply)
		}
		stale += reply.Sweep.StaleRuns
	}
	if stale != 1 {
		t.Errorf("the two ticks cancelled %d stale runs, want 1", stale)
	}
	if cron.Load() != 1 {
		t.Errorf("the two ticks ran the cron sweep %d times, want 1", cron.Load())
	}
	if err := db.QueryRow(ctx, `select status from work_run where id = '63000000-0000-4000-8000-000000000011'`).Scan(&status); err != nil || status != "cancelled" {
		t.Fatalf("the stale run is %q, %v; want cancelled", status, err)
	}
}

func TestTickSweepsSkipWhileAnotherTickHoldsThem(t *testing.T) {
	ctx := context.Background()
	db := testpg.Migrated(t)
	seedOrg(t, db)
	conn, err := db.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, `select pg_advisory_lock(hashtext($1))`, tickLockKey); err != nil {
		t.Fatal(err)
	}
	a := &API{DB: db}
	if got, err := a.TickSweeps(ctx, time.Now()); err != nil || got.Ran {
		t.Fatalf("a tick beside a held one = %+v, %v; want skipped", got, err)
	}
	if _, err := conn.Exec(ctx, `select pg_advisory_unlock(hashtext($1))`, tickLockKey); err != nil {
		t.Fatal(err)
	}
	if got, err := a.TickSweeps(ctx, time.Now()); err != nil || !got.Ran {
		t.Fatalf("a tick alone = %+v, %v; want ran", got, err)
	}
	a.Shared = &cleaningFolders{removed: 3}
	if got, err := a.TickSweeps(ctx, time.Now()); err != nil || got.BucketRemoved != 3 {
		t.Fatalf("a tick of a shared install = %+v, %v; want the bucket clean-up", got, err)
	}
}

type cleaningFolders struct {
	countedFolders
	removed int
}

func (c *cleaningFolders) Clean(context.Context) (int, error) { return c.removed, nil }

func TestReady(t *testing.T) {
	db := testpg.Migrated(t)
	stop, cancel := context.WithCancel(context.Background())
	f := newFront(t)
	f.Ready = &Ready{DB: db, Stop: stop}
	if w := get(f, http.MethodGet, ReadyPath); w.Code != http.StatusOK || w.Body.String() != "ok" {
		t.Fatalf("ready = %d %q", w.Code, w.Body.String())
	}
	if w := get(f, http.MethodPost, ReadyPath); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST ready = %d", w.Code)
	}
	cancel()
	if w := get(f, http.MethodGet, ReadyPath); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("ready while stopping = %d, want 503", w.Code)
	}
}

func TestTickAddsTheDueJobsFirstAndKeepsItsSweepsOnACallerDrop(t *testing.T) {
	ctx := context.Background()
	db := testpg.Migrated(t)
	var schema string
	if err := db.QueryRow(ctx, `select current_schema()`).Scan(&schema); err != nil {
		t.Fatal(err)
	}
	q := &jobs.Queue{Pool: db, Schema: schema + "_river", BossSchema: schema + "_boss", Logf: t.Logf, External: true,
		CronSweep: func(context.Context) error { return nil }}
	t.Cleanup(func() { db.Exec(context.Background(), "drop schema if exists "+q.Schema+" cascade") }) //nolint:errcheck
	if err := q.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}, 2), make(chan struct{})
	sweepErr := make(chan error, 2)
	h := &Wake{Token: "tick-secret", Queue: q, JobsOn: true, MaxSeconds: TickMaxSeconds,
		Sweep: func(ctx context.Context, _ time.Time) (TickSweep, error) {
			entered <- struct{}{}
			<-release
			sweepErr <- ctx.Err()
			return TickSweep{Ran: true}, nil
		}}

	r := httptest.NewRequest(http.MethodPost, TickPath+"?wait=false", nil)
	r.Header.Set("Authorization", "Bearer tick-secret")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var reply wakeReply
	if w.Code != http.StatusAccepted || json.Unmarshal(w.Body.Bytes(), &reply) != nil || reply.Inserted == 0 {
		t.Fatalf("a tick that does not wait answered %d %s", w.Code, w.Body.String())
	}
	<-entered

	caller, drop := context.WithCancel(ctx)
	r = httptest.NewRequest(http.MethodPost, TickPath, nil).WithContext(caller)
	r.Header.Set("Authorization", "Bearer tick-secret")
	done := make(chan struct{})
	go func() {
		h.ServeHTTP(httptest.NewRecorder(), r)
		close(done)
	}()
	<-entered
	drop()
	close(release)
	<-done
	for range 2 {
		if err := <-sweepErr; err != nil {
			t.Fatalf("the sweeps stopped with the caller: %v", err)
		}
	}
}

func TestTickRunsOneDetachedSweepAndStopsItWithWeb(t *testing.T) {
	ctx := context.Background()
	db := testpg.Migrated(t)
	var schema string
	if err := db.QueryRow(ctx, `select current_schema()`).Scan(&schema); err != nil {
		t.Fatal(err)
	}
	q := &jobs.Queue{Pool: db, Schema: schema + "_river", BossSchema: schema + "_boss", Logf: t.Logf, External: true,
		CronSweep: func(context.Context) error { return nil }}
	t.Cleanup(func() { db.Exec(context.Background(), "drop schema if exists "+q.Schema+" cascade") }) //nolint:errcheck
	if err := q.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	stop, stopWeb := context.WithCancel(ctx)
	var calls atomic.Int32
	ended := make(chan error, 3)
	h := &Wake{Token: "tick-secret", Queue: q, JobsOn: true, MaxSeconds: TickMaxSeconds, Stop: stop,
		Sweep: func(ctx context.Context, _ time.Time) (TickSweep, error) {
			calls.Add(1)
			<-ctx.Done()
			ended <- ctx.Err()
			return TickSweep{}, ctx.Err()
		}}
	tick := func() {
		r := httptest.NewRequest(http.MethodPost, TickPath+"?wait=false", nil)
		r.Header.Set("Authorization", "Bearer tick-secret")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusAccepted {
			t.Fatalf("tick: %d %s", w.Code, w.Body.String())
		}
	}
	for range 3 {
		tick()
	}
	time.Sleep(100 * time.Millisecond)
	if n := calls.Load(); n != 1 {
		t.Fatalf("%d detached sweeps run at once, want 1", n)
	}
	stopWeb()
	select {
	case err := <-ended:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("the sweep ended with %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the detached sweep did not stop with web")
	}
}
