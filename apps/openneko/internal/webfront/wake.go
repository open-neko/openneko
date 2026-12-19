package webfront

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/open-neko/neko/apps/openneko/internal/jobs"
)

const (
	WakePath       = "/internal/jobs/wake"
	wakeDefault    = 50 * time.Second
	wakeMaxSeconds = 300
)

// Wake answers WakePath for an outside scheduler, so the jobs of a web that
// gets no processor time between requests still run. It sits outside the
// request gate and the /api/v1 contract.
type Wake struct {
	// Token is the bearer token a call must carry; "" refuses every call.
	Token string
	Queue *jobs.Queue
	// JobsOn is true when this web runs the jobs; a call then only inserts
	// the due cron jobs.
	JobsOn bool
	// Sweep, when set, runs before the jobs on each call.
	Sweep func(context.Context, time.Time) (TickSweep, error)
	// MaxSeconds bounds max_seconds; 0 means 300.
	MaxSeconds int
	// Stop ends the running calls when web stops; their jobs go back to
	// the queue.
	Stop context.Context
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
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if h.Token == "" || !ok || subtle.ConstantTimeCompare([]byte(strings.TrimSpace(got)), []byte(h.Token)) != 1 {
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
	ctx := r.Context()
	if h.Stop != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
		defer context.AfterFunc(h.Stop, cancel)()
	}
	var reply wakeReply
	if h.Sweep != nil {
		sweep, err := h.Sweep(ctx, time.Now())
		if err != nil {
			log.Printf("[jobs-wake] sweep: %v", err)
			writeJSON(w, http.StatusInternalServerError, "the wake call failed")
			return
		}
		reply.Sweep = &sweep
	}
	res, err := h.Queue.Wake(ctx, limit, !h.JobsOn)
	if err != nil && (h.Stop == nil || h.Stop.Err() == nil) {
		log.Printf("[jobs-wake] %v", err)
		writeJSON(w, http.StatusInternalServerError, "the wake call failed")
		return
	}
	reply.WakeResult = res
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(reply)
}
