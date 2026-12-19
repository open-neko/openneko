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

func TestAStoppedDrainHandsItsJobBack(t *testing.T) {
	started := make(chan struct{}, 1)
	q, _ := wakeQueue(t, func(ctx context.Context) error {
		started <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	})
	q.External = true
	queueAction(t, q)
	stop, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := q.Drain(context.Background(), stop, time.Minute)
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
		t.Fatal("the stopped drain did not return")
	}
	if took := time.Since(at); took > wakeStopGrace {
		t.Errorf("the stopped drain took %s", took)
	}
	if states := jobStates(t, q)[KindActionExecute]; states != "retryable " && states != "available " {
		t.Errorf("the job is %q after the stop, want it back in the queue", states)
	}
}

func TestADroppedCallerLetsTheRunningJobFinish(t *testing.T) {
	started, release := make(chan struct{}, 1), make(chan struct{})
	var cancelled error
	q, _ := wakeQueue(t, func(ctx context.Context) error {
		started <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
			cancelled = ctx.Err()
		}
		return cancelled
	})
	q.External = true
	queueAction(t, q)
	caller, drop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := q.Drain(caller, context.Background(), time.Minute)
		done <- err
	}()
	<-started
	drop()
	time.Sleep(wakeStopGrace + time.Second)
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if cancelled != nil {
		t.Fatalf("the dropped caller cancelled the running job: %v", cancelled)
	}
	if states := jobStates(t, q)[KindActionExecute]; states != "completed " {
		t.Errorf("the job is %q, want completed", states)
	}
}

func TestAnInternalWakeKeepsItsGraceForTheRunningJob(t *testing.T) {
	started := make(chan struct{}, 1)
	var cancelled error
	q, _ := wakeQueue(t, func(ctx context.Context) error {
		started <- struct{}{}
		select {
		case <-time.After(time.Second):
		case <-ctx.Done():
			cancelled = ctx.Err()
		}
		return cancelled
	})
	queueAction(t, q)
	caller, drop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_, _ = q.Wake(caller, time.Minute, true)
		close(done)
	}()
	<-started
	drop()
	<-done
	if cancelled != nil {
		t.Fatalf("a dropped caller cancelled the job at once: %v", cancelled)
	}
}
