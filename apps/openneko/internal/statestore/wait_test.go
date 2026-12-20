package statestore

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/dosco/graphjin/core/v3/fstable"

	"github.com/open-neko/neko/apps/openneko/internal/testpg"
)

type slowPuts struct {
	fstable.Backend
	entered chan struct{}
	release chan struct{}
}

func (b *slowPuts) Put(ctx context.Context, key string, r io.Reader, meta fstable.PutMeta) (fstable.Entry, error) {
	b.entered <- struct{}{}
	<-b.release
	return b.Backend.Put(ctx, key, r, meta)
}

func TestATurnPullDoesNotWaitForASlowSend(t *testing.T) {
	pool := testpg.Pool(t, migration)
	ctx := context.Background()
	slow := &slowPuts{Backend: fakeBucket(t), entered: make(chan struct{}, 1), release: make(chan struct{})}
	root := t.TempDir()
	f := &Folders{Pool: pool, Store: slow, List: []Folder{{Name: "agents", Root: root}}}
	writeFile(t, root, "org/uploads/big.csv", "a,b\n", 0o644)
	pushed := make(chan error, 1)
	go func() {
		_, err := f.Push(ctx)
		pushed <- err
	}()
	<-slow.entered

	turnCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	start := time.Now()
	if _, err := f.Pull(turnCtx); err != nil {
		t.Fatalf("the pull failed while a send ran: %v", err)
	}
	if waited := time.Since(start); waited > time.Second {
		t.Fatalf("the pull waited %v for the send", waited)
	}

	sendCtx, cancelSend := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancelSend()
	start = time.Now()
	if _, err := f.Push(sendCtx); err == nil {
		t.Fatal("a second send did not stop at its time limit")
	}
	if waited := time.Since(start); waited > time.Second {
		t.Fatalf("the second send waited %v", waited)
	}
	close(slow.release)
	if err := <-pushed; err != nil {
		t.Fatal(err)
	}
}

func TestCleanWorksInBatches(t *testing.T) {
	pool := testpg.Pool(t, migration)
	ctx := context.Background()
	bucket := fakeBucket(t)
	f := &Folders{Pool: pool, Store: bucket, List: []Folder{{Name: "agents", Root: t.TempDir()}}}
	for i := range cleanBatch*2 + 7 {
		body := string(rune('a'+i%26)) + time.Duration(i).String()
		if _, err := bucket.Put(ctx, blobKey(digestOf(body)), strings.NewReader(body), fstable.PutMeta{}); err != nil {
			t.Fatal(err)
		}
	}
	n, err := f.Clean(ctx, -time.Hour, 1000)
	if err != nil || n != cleanBatch*2+7 {
		t.Fatalf("removed %d of %d: %v", n, cleanBatch*2+7, err)
	}
	n, err = f.Clean(ctx, -time.Hour, 1000)
	if err != nil || n != 0 {
		t.Fatalf("a second clean removed %d: %v", n, err)
	}
}
