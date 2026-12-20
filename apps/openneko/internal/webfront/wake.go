package webfront

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/open-neko/neko/apps/openneko/internal/jobs"
)

const (
	WakePath          = "/internal/jobs/wake"
	wakeDefault       = 50 * time.Second
	wakeMaxSeconds    = 300
	tickInsertTimeout = 30 * time.Second
	tickSweepTimeout  = 5 * time.Minute
)

// Wake answers WakePath for an outside scheduler, so the jobs of a web that
// gets no processor time between requests still run. It sits outside the
// request gate and the /api/v1 contract.
type Wake struct {
	// Token is the bearer token a call must carry; "" refuses every call
	// that Identity does not accept.
	Token string
	// Identity, when set, also accepts a Google ID token of the scheduler.
	Identity *TickIdentity
	Queue    *jobs.Queue
	// JobsOn is true when this web runs the jobs; a call then only inserts
	// the due cron jobs.
	JobsOn bool
	// Sweep, when set, makes the call a tick: it adds the due jobs, then runs
	// the sweeps and the queue. With ?wait=false a tick answers at once and
	// does the sweeps and the queue after the answer.
	Sweep func(context.Context, time.Time) (TickSweep, error)
	// MaxSeconds bounds max_seconds; 0 means 300.
	MaxSeconds int
	// Stop ends the queue work of a tick when web stops; the running jobs
	// go back to the queue.
	Stop context.Context

	detached atomic.Bool
}

type wakeReply struct {
	jobs.WakeResult
	Sweep *TickSweep `json:"sweep,omitempty"`
}

func (h *Wake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, "use POST")
		return
	}
	if !h.authorized(r) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="jobs-wake"`)
		writeJSON(w, http.StatusUnauthorized, "a valid wake token is required")
		return
	}
	most := h.MaxSeconds
	if most <= 0 {
		most = wakeMaxSeconds
	}
	limit := wakeDefault
	if raw := r.URL.Query().Get("max_seconds"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > most {
			writeJSON(w, http.StatusBadRequest, fmt.Sprintf("max_seconds must be a whole number from 1 to %d", most))
			return
		}
		limit = time.Duration(n) * time.Second
	}
	if h.Sweep == nil {
		res, err := h.Queue.Wake(r.Context(), limit, !h.JobsOn)
		if err != nil {
			log.Printf("[jobs-wake] %v", err)
			writeJSON(w, http.StatusInternalServerError, "the wake call failed")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(wakeReply{WakeResult: res})
		return
	}
	now := time.Now()
	insertCtx, cancelInsert := context.WithTimeout(context.WithoutCancel(r.Context()), tickInsertTimeout)
	inserted, err := h.Queue.InsertDue(insertCtx, now)
	cancelInsert()
	if err != nil {
		log.Printf("[jobs-wake] %v", err)
		writeJSON(w, http.StatusInternalServerError, "the wake call failed")
		return
	}
	if r.URL.Query().Get("wait") == "false" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(wakeReply{WakeResult: jobs.WakeResult{Inserted: inserted}})
		if h.detached.CompareAndSwap(false, true) {
			go h.after(now, limit)
		} else {
			log.Printf("[jobs-wake] the work of an earlier tick still runs; this tick only added the due jobs")
		}
		return
	}
	reply := wakeReply{}
	sweep := h.sweep(context.WithoutCancel(r.Context()), now)
	reply.Sweep = &sweep
	res := jobs.WakeResult{}
	if !h.JobsOn {
		if res, err = h.Queue.Drain(r.Context(), h.stop(), limit); err != nil {
			log.Printf("[jobs-wake] %v", err)
			writeJSON(w, http.StatusInternalServerError, "the wake call failed")
			return
		}
	}
	res.Inserted = inserted
	reply.WakeResult = res
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(reply)
}

// sweep runs the sweeps for at most tickSweepTimeout.
func (h *Wake) sweep(parent context.Context, now time.Time) TickSweep {
	ctx, cancel := context.WithTimeout(parent, tickSweepTimeout)
	defer cancel()
	out, err := h.Sweep(ctx, now)
	if err != nil {
		log.Printf("[jobs-wake] sweep: %v", err)
		out.Errors = append(out.Errors, "sweeps")
	}
	return out
}

// after does the work of a call that got its answer at once. Only one runs
// at a time, and it ends when web stops.
func (h *Wake) after(now time.Time, limit time.Duration) {
	defer h.detached.Store(false)
	h.sweep(h.stop(), now)
	if !h.JobsOn && h.stop().Err() == nil {
		if _, err := h.Queue.Drain(context.Background(), h.stop(), limit); err != nil {
			log.Printf("[jobs-wake] %v", err)
		}
	}
}

func (h *Wake) stop() context.Context {
	if h.Stop != nil {
		return h.Stop
	}
	return context.Background()
}

func (h *Wake) authorized(r *http.Request) bool {
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return false
	}
	got = strings.TrimSpace(got)
	if h.Token != "" && subtle.ConstantTimeCompare([]byte(got), []byte(h.Token)) == 1 {
		return true
	}
	if h.Identity == nil {
		return false
	}
	if err := h.Identity.Verify(r.Context(), got, time.Now()); err != nil {
		if !errors.Is(err, errTickToken) {
			log.Printf("[jobs-wake] %v", err)
		}
		return false
	}
	return true
}
