package jobs

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestExternalQueueSchedulesNoJob(t *testing.T) {
	q := &Queue{MetricsOn: true}
	if got := len(q.periodic()); got != len(cronJobs) {
		t.Fatalf("the default queue schedules %d jobs, want %d", got, len(cronJobs))
	}
	q.External = true
	if got := q.periodic(); got != nil {
		t.Fatalf("the external queue schedules %d jobs, want none", len(got))
	}
}

func TestTwoParallelWakesRunEachDueJobOnce(t *testing.T) {
	ctx := context.Background()
	q, c := wakeQueue(t, nil)
	q.External = true
	queueAction(t, q)
	var wg sync.WaitGroup
	results := make([]WakeResult, 2)
	errs := make([]error, 2)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], errs[i] = q.Wake(ctx, 30*time.Second, true)
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("wake %d: %v", i, err)
		}
	}
	if got := results[0].Inserted + results[1].Inserted; got != len(cronJobs) {
		t.Fatalf("the two wakes inserted %d jobs, want %d", got, len(cronJobs))
	}
	if got := results[0].Ran + results[1].Ran; got != len(cronJobs)+1 {
		t.Fatalf("the two wakes ran %d jobs, want %d", got, len(cronJobs)+1)
	}
	for name, n := range map[string]int32{"metric": c.metric.Load(), "memory": c.memory.Load(), "cron": c.cron.Load(), "directory": c.directory.Load(),
		"bots": c.bots.Load(), "action": c.action.Load(), "api": c.api.Load(), "sso": c.sso.Load()} {
		if n != 1 {
			t.Errorf("%s ran %d times, want 1", name, n)
		}
	}
}

func TestAStoppedWakeHandsItsJobBack(t *testing.T) {
	started := make(chan struct{}, 1)
	q, _ := wakeQueue(t, func(ctx context.Context) error {
		started <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	})
	q.External = true
	queueAction(t, q)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := q.Wake(ctx, time.Minute, true)
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(30 * time.Second):
		t.Fatal("the job did not start")
	}
	at := time.Now()
	cancel()
	select {
	case <-done:
	case <-time.After(wakeStopGrace + 5*time.Second):
		t.Fatal("the stopped wake did not return")
	}
	if took := time.Since(at); took > wakeStopGrace {
		t.Errorf("the stopped wake took %s", took)
	}
	if states := jobStates(t, q)[KindActionExecute]; states != "retryable " && states != "available " {
		t.Errorf("the job is %q after the stop, want it back in the queue", states)
	}
}
