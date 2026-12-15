//go:build linux

// Command openneko-computer gives each person one Linux desktop with a
// browser. OpenNeko reaches it by URL with a key. It holds no secret of
// OpenNeko.
package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const minKeyLength = 32

func envOr(name, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return fallback
}

func main() {
	key := os.Getenv("OPENNEKO_COMPUTER_KEY")
	if len(key) < minKeyLength {
		fmt.Fprintf(os.Stderr, "openneko computer: set OPENNEKO_COMPUTER_KEY to at least %d characters; make one with: openssl rand -hex 32\n", minKeyLength)
		os.Exit(1)
	}
	idle, err := time.ParseDuration(envOr("OPENNEKO_COMPUTER_IDLE", "15m"))
	if err != nil || idle < time.Minute {
		fmt.Fprintln(os.Stderr, "openneko computer: OPENNEKO_COMPUTER_IDLE must be a duration of one minute or more, for example 15m")
		os.Exit(1)
	}
	awake, err := strconv.Atoi(envOr("OPENNEKO_COMPUTER_MAX_AWAKE", "4"))
	if err != nil || awake < 1 {
		fmt.Fprintln(os.Stderr, "openneko computer: OPENNEKO_COMPUTER_MAX_AWAKE must be 1 or more")
		os.Exit(1)
	}
	if os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "openneko computer: run as root in the container: each person gets their own Linux user")
		os.Exit(1)
	}
	for _, stale := range []string{"/run/desktop", "/run/user"} {
		_ = os.RemoveAll(stale)
		_ = os.MkdirAll(stale, 0o755)
	}
	_ = os.MkdirAll("/tmp/.X11-unix", 0o1777)
	_ = os.Chmod("/tmp/.X11-unix", 0o1777|os.ModeSticky)
	if out, err := exec.Command("/usr/local/bin/net-limit").CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "openneko computer: cannot limit the network of the desktops, so the service does not start (the container needs NET_ADMIN): %v\n%s", err, out)
		os.Exit(1)
	}
	s := &Server{Key: key, Homes: envOr("OPENNEKO_COMPUTER_HOMES", "/data/homes"), Idle: idle, MaxAwake: awake, desktops: map[string]*desktop{}}
	if err := s.loadUsers(); err != nil {
		fmt.Fprintf(os.Stderr, "openneko computer: %v\n", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	listener, err := net.Listen("tcp", envOr("OPENNEKO_COMPUTER_LISTEN", ":8092"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "openneko computer: %v\n", err)
		os.Exit(1)
	}
	server := &http.Server{Handler: s.handler(), ReadHeaderTimeout: 10 * time.Second}
	go s.sleepIdle(ctx)
	go func() {
		<-ctx.Done()
		s.stopAll()
		shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shut)
	}()
	fmt.Fprintf(os.Stderr, "openneko computer: listening on %s\n", listener.Addr())
	if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
