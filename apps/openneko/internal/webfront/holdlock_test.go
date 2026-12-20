package webfront

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/open-neko/neko/apps/openneko/internal/testpg"
)

func TestTheCredentialLockWaitsOnlyUntilItsLimit(t *testing.T) {
	a := &API{DB: testpg.Pool(t)}
	unlock, err := a.lockScalekitCredential(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, api := range []*API{a, {}} {
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		start := time.Now()
		_, err := api.lockScalekitCredential(ctx)
		cancel()
		if !errors.Is(err, errLockBusy) || time.Since(start) > 2*time.Second {
			t.Fatalf("a second lock: %v after %v", err, time.Since(start))
		}
	}
	unlock()
	again, err := a.lockScalekitCredential(context.Background())
	if err != nil {
		t.Fatalf("the lock was not free after unlock: %v", err)
	}
	again()

	other := &API{DB: testpg.Pool(t)}
	release, err := other.holdLock(context.Background(), "pack-oauth:org:pack:key")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, err := other.holdLock(ctx, "pack-oauth:org:pack:key"); !errors.Is(err, errLockBusy) {
		t.Fatalf("a second database lock: %v", err)
	}
	release()
}
