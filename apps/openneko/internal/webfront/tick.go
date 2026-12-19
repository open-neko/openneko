package webfront

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	TickPath  = "/internal/tick"
	ReadyPath = "/readyz"

	SchedulerEnv = "OPENNEKO_SCHEDULER"
	// TickMaxSeconds bounds a tick on a web with an outside scheduler: one
	// tick may hold a long agent run inside a 60-minute request.
	TickMaxSeconds = 3540

	readyTimeout = 2 * time.Second
	tickLockKey  = "openneko-tick"
)

// SchedulerMode reads OPENNEKO_SCHEDULER: "internal" (the default) runs the
// timers inside web; "external" leaves them to an outside scheduler that
// calls TickPath.
func SchedulerMode() (string, error) {
	switch v := strings.ToLower(strings.TrimSpace(os.Getenv(SchedulerEnv))); v {
	case "", "internal":
		return "internal", nil
	case "external":
		return "external", nil
	default:
		return "", fmt.Errorf("%s must be internal or external, not %q", SchedulerEnv, v)
	}
}

func schedulerExternal() bool {
	mode, _ := SchedulerMode()
	return mode == "external"
}

// TickSweep is what the sweeps of one tick did. Ran is false when another
// tick held the sweeps.
type TickSweep struct {
	Ran            bool     `json:"ran"`
	StaleRuns      int      `json:"staleRuns"`
	OAuthRefreshed int      `json:"oauthRefreshed"`
	InboundPruned  int64    `json:"inboundPruned"`
	BucketRemoved  int      `json:"bucketRemoved,omitempty"`
	Errors         []string `json:"errors,omitempty"`
}

// TickSweeps does once the timed work that web does on its own timers when
// no outside scheduler calls it: the stale-run sweep, the pack OAuth
// refresh, the retry and prune of inbound channel messages, the clean-up of
// the shared bucket, and the daily update check. A lock in the database lets one tick at a time do them;
// another tick skips them.
func (a *API) TickSweeps(ctx context.Context, now time.Time) (TickSweep, error) {
	var out TickSweep
	conn, err := a.DB.Acquire(ctx)
	if err != nil {
		return out, err
	}
	defer conn.Release()
	var locked bool
	if err := conn.QueryRow(ctx, `select pg_try_advisory_lock(hashtext($1))`, tickLockKey).Scan(&locked); err != nil {
		return out, err
	}
	if !locked {
		return out, nil
	}
	defer func() {
		unlock, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_, _ = conn.Exec(unlock, `select pg_advisory_unlock(hashtext($1))`, tickLockKey)
	}()
	out.Ran = true
	fail := func(what string, err error) {
		log.Printf("[tick] %s failed: %v", what, err)
		out.Errors = append(out.Errors, what)
	}
	if out.StaleRuns, err = a.ReconcileStaleRuns(ctx, now, staleRunMinAge()); err != nil {
		fail("stale-run sweep", err)
	}
	if out.OAuthRefreshed, err = a.RefreshPackOAuth(ctx); err != nil {
		fail("pack OAuth refresh", err)
	}
	a.retryPendingInbound(ctx)
	if out.InboundPruned, err = a.pruneInboundDedup(ctx, now); err != nil {
		fail("inbound prune", err)
	}
	if a.Shared != nil {
		if out.BucketRemoved, err = a.Shared.Clean(ctx); err != nil {
			fail("shared bucket clean-up", err)
		}
	}
	if err := a.recordTick(ctx, now); err != nil {
		fail("tick record", err)
	}
	a.CheckRelease(ctx, now)
	return out, nil
}

// Ready answers ReadyPath: 200 while web can reach its own database and is
// not stopping. It calls no model and reads no customer data.
type Ready struct {
	DB   *pgxpool.Pool
	Stop context.Context
}

func (h *Ready) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if h.Stop != nil && h.Stop.Err() != nil {
		http.Error(w, "stopping", http.StatusServiceUnavailable)
		return
	}
	if h.DB != nil {
		ctx, cancel := context.WithTimeout(r.Context(), readyTimeout)
		defer cancel()
		if err := h.DB.Ping(ctx); err != nil {
			http.Error(w, "the database does not answer", http.StatusServiceUnavailable)
			return
		}
	}
	_, _ = w.Write([]byte("ok"))
}

// OrgFoldersRoot holds each organization's agent folder: its skills, memory
// files and chat uploads.
func OrgFoldersRoot() string { return filepath.Dir(orgAgentRoot("_")) }

// GraphjinFolder is the folder of the DeepORG that OpenNeko runs; "" when it
// runs none.
func GraphjinFolder() string { return graphjinFolder() }
