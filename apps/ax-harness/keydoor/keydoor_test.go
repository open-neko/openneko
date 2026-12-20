package keydoor

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDialWaitsForADoorThatRefusesForAMoment(t *testing.T) {
	dir, err := os.MkdirTemp("", "door")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "d.sock")
	first, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	first.SetUnlinkOnClose(false)
	first.Close()
	opened := make(chan *net.UnixListener, 1)
	go func() {
		time.Sleep(40 * time.Millisecond)
		os.Remove(path)
		l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
		if err != nil {
			t.Error(err)
		}
		opened <- l
	}()
	conn, err := dialSocket(context.Background(), path)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	conn.Close()
	if l := <-opened; l != nil {
		l.Close()
	}
}

func TestDialStopsWhenTheContextEnds(t *testing.T) {
	dir, err := os.MkdirTemp("", "door")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "d.sock")
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	l.SetUnlinkOnClose(false)
	l.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := dialSocket(ctx, path); err == nil {
		t.Fatal("a door that refuses answered")
	}
	if took := time.Since(start); took > 200*time.Millisecond {
		t.Fatalf("the dial waited %v after the context ended", took)
	}
}
