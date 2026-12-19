package webfront

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/open-neko/neko/apps/openneko/internal/packs"
)

const (
	packEventWindow = 5 * time.Minute
	packEventLimit  = 64 << 10
)

var packEventID = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)

// packEvent is POST /api/v1/hooks/packs/{packId}: a signed event from the
// outside service of a pack. The key names the pack; the signature covers
// the time, the event id and the body; a second copy of an event id gets no
// second run; and the event reaches only the subscriptions of the pack's own
// workflows.
func (a *API) packEvent(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	k, err := a.packKeyFrom(ctx, r.Header.Get("Authorization"))
	if k != nil && k.PackID != r.PathValue("packId") {
		k, err = nil, nil
	}
	if !a.packKeyAnswer(w, r, k, "send_event", err) || !a.packKeyAdmit(w, r, k, "send_event") {
		return
	}
	refuse := func(status int, reason string) {
		a.packKeyAudit(ctx, k, "send_event", "", doorRefusal(reason))
		sendError(w, status, reason)
	}
	if !k.holds(packs.RightSendEvents) {
		refuse(http.StatusForbidden, "this access key cannot send events")
		return
	}
	body, err := readPackBody(r, packEventLimit)
	if errors.Is(err, errPackTooLarge) {
		refuse(http.StatusRequestEntityTooLarge, "the event is larger than 64 KB")
		return
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	eventID := r.Header.Get("X-OpenNeko-Event-Id")
	stamp := r.Header.Get("X-OpenNeko-Timestamp")
	if !packEventID.MatchString(eventID) {
		refuse(http.StatusBadRequest, "send X-OpenNeko-Event-Id with an id of 128 letters, digits, dots, colons, dashes or underscores")
		return
	}
	seconds, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil {
		refuse(http.StatusBadRequest, "send X-OpenNeko-Timestamp in seconds since 1970")
		return
	}
	if d := time.Since(time.Unix(seconds, 0)); d > packEventWindow || d < -packEventWindow {
		refuse(http.StatusUnauthorized, "the event time is more than five minutes from the server time")
		return
	}
	secret, err := a.packEventSecret(k.ID, k.verifier)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if !packEventSigned(secret, stamp, eventID, body, r.Header.Get("X-OpenNeko-Signature")) {
		refuse(http.StatusUnauthorized, "the event signature does not match")
		return
	}
	parsed, err := jsParse(body)
	event, ok := parsed.(*jsObj)
	if err != nil || !ok {
		refuse(http.StatusBadRequest, "the event body must be a JSON object")
		return
	}
	name := jsStringOrEmpty(event.vals["event"])
	if !slices.Contains(k.Events, name) {
		refuse(http.StatusBadRequest, "the pack does not declare the event "+strconv.Quote(name))
		return
	}
	_, _ = a.DB.Exec(ctx, `delete from pack_service_event where received_at < now() - interval '1 day'`)
	source := k.PackID
	var result externalEventDispatchResult
	duplicate := false
	work := context.WithoutCancel(ctx)
	err = pgx.BeginFunc(work, a.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(work, `insert into pack_service_event (key_id, event_id) values ($1, $2) on conflict do nothing`, k.ID, eventID)
		if err != nil {
			return err
		}
		if duplicate = tag.RowsAffected() == 0; duplicate {
			return nil
		}
		result, err = a.dispatchPackEvent(work, tx, k, externalEventMatch{Name: name, Source: &source,
			Payload: event.vals["data"], DedupeKey: k.ID + ":" + eventID})
		return err
	})
	if duplicate {
		a.packKeyAudit(ctx, k, "send_event", "", doorRefusal("a second copy of event "+eventID))
		sendJSON(w, http.StatusOK, map[string]any{"duplicate": true, "matched": 0, "enqueued": 0})
		return
	}
	a.packKeyAudit(ctx, k, "send_event", "", err)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	sendJSON(w, http.StatusOK, map[string]any{"duplicate": false, "matched": result.Matched, "enqueued": result.Enqueued})
}

func packEventSigned(secret []byte, stamp, eventID string, body []byte, header string) bool {
	got, err := hex.DecodeString(strings.TrimPrefix(strings.TrimSpace(header), "sha256="))
	if err != nil || len(got) != sha256.Size {
		return false
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(stamp + "." + eventID + "."))
	mac.Write(body)
	return hmac.Equal(got, mac.Sum(nil))
}

// dispatchPackEvent gives an event of a pack's service to the enabled
// event subscriptions of the pack's own workflows.
func (a *API) dispatchPackEvent(ctx context.Context, tx pgx.Tx, k *packKey, event externalEventMatch) (externalEventDispatchResult, error) {
	held, err := a.heldItems(ctx, actor{OrgID: k.OrgID, PackID: k.PackID}, "workflow")
	if err != nil {
		return externalEventDispatchResult{}, err
	}
	rows, err := a.DB.Query(ctx, `
		select id::text, org_id, workflow_id::text, filter::text, max_concurrent_runs, idempotency_key_template
		from subscription
		where enabled = true and source_kind = 'external_event' and org_id = $1 and workflow_id::text = any($2::text[])
		order by created_at asc, id asc`, k.OrgID, heldList(held))
	if err != nil {
		return externalEventDispatchResult{}, err
	}
	var subs []externalEventSubscription
	for rows.Next() {
		var sub externalEventSubscription
		var filterText string
		if err := rows.Scan(&sub.ID, &sub.OrgID, &sub.WorkflowID, &filterText, &sub.MaxConcurrentRuns, &sub.IdempotencyKeyTemplate); err != nil {
			rows.Close()
			return externalEventDispatchResult{}, err
		}
		sub.Filter, _ = jsParse([]byte(filterText))
		if externalEventFilterMatches(sub.Filter, event) {
			subs = append(subs, sub)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return externalEventDispatchResult{}, err
	}
	out := externalEventDispatchResult{Matched: len(subs), Decisions: []externalEventDecision{}}
	for _, sub := range subs {
		d, err := a.handleExternalEventMatch(ctx, tx, sub, event)
		if err != nil {
			return externalEventDispatchResult{}, err
		}
		if d.Action == "enqueued" {
			out.Enqueued++
		}
		out.Decisions = append(out.Decisions, d)
	}
	return out, nil
}
