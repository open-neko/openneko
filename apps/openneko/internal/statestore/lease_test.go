package statestore

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/open-neko/neko/apps/openneko/internal/testpg"
)

func TestOneCopyHoldsTheLeaseAndAnotherTakesItOver(t *testing.T) {
	pool := testpg.Pool(t, "0185_install_state.sql")
	ctx := context.Background()
	var running, starts, holder atomic.Int32
	copyOf := func(id int32) context.CancelFunc {
		c, cancel := context.WithCancel(ctx)
		go HoldLease(c, pool, t.Name(), 50*time.Millisecond, func(run context.Context) {
			holder.Store(id)
			starts.Add(1)
			running.Add(1)
			go func() { <-run.Done(); running.Add(-1) }()
		})
		return cancel
	}
	stops := map[int32]context.CancelFunc{1: copyOf(1), 2: copyOf(2)}
	defer stops[1]()
	defer stops[2]()
	waitFor(t, &starts, &running, func() bool { return starts.Load() == 1 })
	time.Sleep(300 * time.Millisecond)
	if starts.Load() != 1 || running.Load() != 1 {
		t.Fatalf("two copies hold the lease: starts=%d running=%d", starts.Load(), running.Load())
	}
	var rows int
	if err := pool.QueryRow(ctx, `select count(*) from install_state where name = $1 and value ? 'holder'`, "lease:"+t.Name()).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("the lease is not a row of the database: %d %v", rows, err)
	}
	first := holder.Load()
	stops[first]()
	waitFor(t, &starts, &running, func() bool { return starts.Load() == 2 && running.Load() == 1 })
	if holder.Load() == first {
		t.Fatal("the stopped copy took the lease again")
	}
}

func waitFor(t *testing.T, starts, running *atomic.Int32, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out: starts=%d running=%d", starts.Load(), running.Load())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestALeaseThatIsNotRenewedEnds(t *testing.T) {
	pool := testpg.Pool(t, "0185_install_state.sql")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ended := make(chan struct{})
	go HoldLease(ctx, pool, t.Name(), 50*time.Millisecond, func(run context.Context) {
		go func() { <-run.Done(); close(ended) }()
	})
	time.Sleep(200 * time.Millisecond)
	if _, err := pool.Exec(ctx, `update install_state set value = '{"holder":"another copy"}' where name = $1`, "lease:"+t.Name()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the copy kept running after it lost the lease")
	}
}
