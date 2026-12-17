package webfront

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// personEvent is one notice on the person_event channel: a chat, a run, a reaction, a
// bot, a computer, a workflow run, an approval or the profile changed. It names ids only; the client reads the change
// through the API.
type personEvent struct {
	Org    string `json:"o"`
	User   string `json:"u"`
	Type   string `json:"t"`
	Thread string `json:"thread"`
	Run    string `json:"run"`
	Status string `json:"status"`
}

// eventHub gives the notices of one database connection to each open client
// stream of this process.
type eventHub struct {
	mu      sync.Mutex
	subs    map[*eventSub]struct{}
	started bool
}

type eventSub struct {
	org    string
	events chan personEvent
}

const personEventBuffer = 256

// orgEvents are the notices that each signed-in person of the organization
// gets. They carry the type only.
var orgEvents = map[string]bool{"resync": true, "workflow_runs": true, "approvals": true, "profile": true}

func (a *API) subscribePerson(org string) (*eventSub, func()) {
	h := &a.personHub
	sub := &eventSub{org: org, events: make(chan personEvent, personEventBuffer)}
	h.mu.Lock()
	if h.subs == nil {
		h.subs = map[*eventSub]struct{}{}
	}
	h.subs[sub] = struct{}{}
	if !h.started {
		h.started = true
		go a.listenPersonEvents()
	}
	h.mu.Unlock()
	return sub, func() {
		h.mu.Lock()
		delete(h.subs, sub)
		h.mu.Unlock()
	}
}

func (h *eventHub) send(e personEvent) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for sub := range h.subs {
		if e.Org != "" && e.Org != sub.org {
			continue
		}
		select {
		case sub.events <- e:
		default:
			// A stream that fell behind reads everything again.
			for len(sub.events) > 0 {
				<-sub.events
			}
			sub.events <- personEvent{Type: "resync"}
		}
	}
}

func (a *API) listenPersonEvents() {
	for {
		err := a.listenPersonEventsOnce(context.Background())
		log.Printf("[person-events] the listener stopped; it starts again: %v", err)
		a.personHub.send(personEvent{Type: "resync"})
		time.Sleep(time.Second)
	}
}

func (a *API) listenPersonEventsOnce(ctx context.Context) error {
	conn, err := pgx.ConnectConfig(ctx, a.DB.Config().ConnConfig.Copy())
	if err != nil {
		return err
	}
	defer conn.Close(context.Background())
	if _, err := conn.Exec(ctx, `listen person_event`); err != nil {
		return err
	}
	// A notice sent before the listen is lost: each stream reads again.
	a.personHub.send(personEvent{Type: "resync"})
	for {
		note, err := conn.WaitForNotification(ctx)
		if err != nil {
			return err
		}
		var e personEvent
		if json.Unmarshal([]byte(note.Payload), &e) == nil && e.Type != "" {
			a.personHub.send(e)
		}
	}
}

// notifyPerson tells the open streams of one person that something of
// theirs changed.
func (a *API) notifyPerson(ctx context.Context, orgID, userID, kind string) {
	raw, _ := json.Marshal(personEvent{Org: orgID, User: userID, Type: kind})
	if _, err := a.DB.Exec(ctx, `select pg_notify('person_event', $1)`, string(raw)); err != nil {
		log.Printf("[person-events] notify failed: %v", err)
	}
}

// personEventStream is GET /api/v1/my/events: a server-sent event for each
// change that the person can see. A client reads the change through the
// API, and reads everything again after "hello" and "resync".
func (a *API) personEventStream(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	act, err := a.currentActor(ctx, r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if act.UserID == "" {
		sendError(w, http.StatusUnauthorized, "sign in first")
		return
	}
	sub, unsubscribe := a.subscribePerson(act.OrgID)
	defer unsubscribe()

	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache, no-transform")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	write := func(v map[string]string) bool {
		raw, _ := json.Marshal(v)
		if _, err := w.Write([]byte("data: " + string(raw) + "\n\n")); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	if !write(map[string]string{"type": "hello"}) {
		return
	}
	readable := map[string]bool{}
	end := time.NewTimer(runStreamLifetime)
	defer end.Stop()
	keepalive := time.NewTicker(runStreamKeepalive)
	defer keepalive.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-end.C:
			return
		case <-keepalive.C:
			if _, err := w.Write([]byte(": keepalive\n\n")); err != nil || rc.Flush() != nil {
				return
			}
		case e := <-sub.events:
			if e.User != "" && e.User != act.UserID {
				continue
			}
			out := map[string]string{"type": e.Type}
			if e.Thread != "" {
				ok, known := readable[e.Thread]
				if !known {
					ok, err = a.workThreadOwned(ctx, act, e.Thread)
					if err != nil {
						return
					}
					if len(readable) < 2000 {
						readable[e.Thread] = ok
					}
				}
				if !ok {
					continue
				}
				out["threadId"] = e.Thread
			} else if e.User == "" && !orgEvents[e.Type] {
				continue
			}
			if e.Run != "" {
				out["runId"], out["status"] = e.Run, e.Status
			}
			if !write(out) {
				return
			}
		}
	}
}
