// Command openneko-computer gives each person one Linux desktop with a
// browser, in a container of its own. OpenNeko reaches it by URL with a
// key. It holds no secret of OpenNeko.
package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const minKeyLength = 32

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,40}$`)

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
	s := &Server{
		Key: key, Idle: idle, MaxAwake: awake, desktops: map[string]*desktop{},
		Name:   envOr("OPENNEKO_COMPUTER_NAME", "openneko-desktop"),
		Image:  envOr("OPENNEKO_COMPUTER_DESKTOP_IMAGE", "openneko-computer-desktop"),
		Memory: envOr("OPENNEKO_COMPUTER_MEMORY", "1g"),
		CPUs:   envOr("OPENNEKO_COMPUTER_CPUS", "1"),
	}
	if !namePattern.MatchString(s.Name) {
		fmt.Fprintln(os.Stderr, "openneko computer: OPENNEKO_COMPUTER_NAME has lower-case letters, digits and hyphens only")
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := s.prepare(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "openneko computer: %v\n", err)
		os.Exit(1)
	}
	listener, err := net.Listen("tcp", envOr("OPENNEKO_COMPUTER_LISTEN", ":8092"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "openneko computer: %v\n", err)
		os.Exit(1)
	}
	server := &http.Server{Handler: s.handler(), ReadHeaderTimeout: 10 * time.Second}
	go s.sleepIdle(ctx)
	go func() {
		<-ctx.Done()
		end, cancelEnd := context.WithTimeout(context.Background(), 60*time.Second)
		s.stopAll(end)
		cancelEnd()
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
