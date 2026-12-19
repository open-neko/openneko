package webfront

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const undoChoicesMax = 5

// packTimezone is the value of the pack's first timezone input, or UTC.
func packTimezone(pack *installedPack) string {
	for _, in := range pack.bundle.Manifest.Inputs {
		if in.Type != "timezone" {
			continue
		}
		if tz, ok := pack.inputs[in.Key].(string); ok && tz != "" {
			if _, err := time.LoadLocation(tz); err == nil {
				return tz
			}
		}
	}
	return "UTC"
}

// changeTime says when a change happened, such as "today at 3:12 PM EST".
func changeTime(at time.Time, tz string, now time.Time) string {
	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc = time.UTC
	}
	at, now = at.In(loc), now.In(loc)
	clock := at.Format("3:04 PM MST")
	day := func(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc) }
	switch day(now).Sub(day(at)).Hours() / 24 {
	case 0:
		return "today at " + clock
	case 1:
		return "yesterday at " + clock
	}
	if at.Year() == now.Year() {
		return at.Format("Jan 2") + " at " + clock
	}
	return at.Format("Jan 2, 2006") + " at " + clock
}

type undoCandidate struct {
	id, operation string
	at            time.Time
	refs          []string
	kind, scope   string
	runID         string
}

// undoCandidates lists the applied changes of a pack that the person who
// asks may undo, newest first. A change that an applied undo reverted, an
// undo itself and a change with no safe inverse are not in the list.
func (a *API) undoCandidates(ctx context.Context, req *actionRequestRecord, pack *installedPack, entityRef string) ([]undoCandidate, error) {
	defs, err := a.packChangesetDefinitions(ctx, req.OrgID, pack.id)
	if err != nil {
		return nil, err
	}
	reversible := map[string]bool{}
	for _, def := range defs {
		for name, op := range def.Adapter.Operations {
			reversible[name] = op.Reversible && op.InverseOperation != ""
		}
	}
	rows, err := a.DB.Query(ctx, `
		select c.id::text, c.operation_id, coalesce(c.executed_at, c.updated_at),
		       array_agg(distinct cr.entity_ref order by cr.entity_ref),
		       coalesce(r.kind, ''), coalesce(r.scope, ''), coalesce(r.workflow_run_id::text, '')
		  from action_changeset c
		  join action_changeset_row cr on cr.changeset_id = c.id and cr.status = 'applied'
		  left join action_request r on r.id = c.action_request_id
		 where c.org_id = $1 and c.pack_id = $2 and c.status in ('applied', 'partially_applied') and c.inverse_of_id is null
		   and not exists (select 1 from action_changeset u where u.inverse_of_id = c.id and u.status in ('applied', 'partially_applied'))
		   and ($3 = '' or exists (select 1 from action_changeset_row x where x.changeset_id = c.id and x.status = 'applied' and lower(x.entity_ref) = lower($3)))
		 group by c.id, r.kind, r.scope, r.workflow_run_id
		 order by coalesce(c.executed_at, c.updated_at) desc limit 50`, req.OrgID, pack.id, entityRef)
	if err != nil {
		return nil, err
	}
	found, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (undoCandidate, error) {
		var c undoCandidate
		return c, row.Scan(&c.id, &c.operation, &c.at, &c.refs, &c.kind, &c.scope, &c.runID)
	})
	if err != nil {
		return nil, err
	}
	var runIDs []string
	for _, c := range found {
		if c.runID != "" {
			runIDs = append(runIDs, c.runID)
		}
	}
	visible, err := a.undoVisibility(ctx, req, runIDs)
	if err != nil {
		return nil, err
	}
	out := []undoCandidate{}
	for _, c := range found {
		if reversible[c.operation] && visible(c.kind, c.scope, c.runID) {
			out = append(out, c)
		}
	}
	return out, nil
}

// undoVisibility tells which earlier changes the person or run that asks
// for an undo may see. A request with no run and no person sees only what
// an actor with no grants sees.
func (a *API) undoVisibility(ctx context.Context, req *actionRequestRecord, runIDs []string) (func(kind, scope, runID string) bool, error) {
	act := actor{OrgID: req.OrgID}
	switch {
	case req.WorkRunID != nil && *req.WorkRunID != "":
		held, err := a.entitlementActorForRun(ctx, req.OrgID, *req.WorkRunID)
		if err != nil {
			return nil, err
		}
		if held != nil {
			act = *held
		}
	case req.ActorUserID != nil && *req.ActorUserID != "":
		held, err := a.runEntitlement(ctx, req.OrgID, runActorRow{UserID: *req.ActorUserID}, "")
		if err != nil {
			return nil, err
		}
		act = held
	}
	visible, err := a.actionRecordVisibility(ctx, act, runIDs)
	if err != nil {
		return nil, err
	}
	return func(kind, scope, runID string) bool { return kind == "" || visible(kind, scope, runID) }, nil
}

// resolveUndoTarget finds the change that an undo with no change id means:
// the newest change of the named record, or the newest change when the
// recent changes are all about the same records.
func (a *API) resolveUndoTarget(ctx context.Context, req *actionRequestRecord, pack *installedPack, entityRef string) (string, error) {
	found, err := a.undoCandidates(ctx, req, pack, entityRef)
	if err != nil {
		return "", err
	}
	if len(found) == 0 {
		if entityRef != "" {
			return "", fmt.Errorf("OpenNeko finds no applied %s change of %s that it can undo.", pack.name, entityRef)
		}
		return "", fmt.Errorf("OpenNeko finds no applied %s change that it can undo.", pack.name)
	}
	recent := found[:min(len(found), undoChoicesMax)]
	if entityRef != "" || !slices.ContainsFunc(recent, func(c undoCandidate) bool { return !slices.Equal(c.refs, recent[0].refs) }) {
		return found[0].id, nil
	}
	tz := packTimezone(pack)
	now := time.Now()
	lines := make([]string, len(recent))
	for i, c := range recent {
		lines[i] = a.undoChoice(ctx, req.OrgID, pack, c, tz, now)
	}
	return "", fmt.Errorf("Several %s changes can be undone. Ask which one to undo, then give its record in entity_ref: %s",
		pack.name, strings.Join(lines, " "))
}

// undoChoice names one change that can be undone in business words.
func (a *API) undoChoice(ctx context.Context, orgID string, pack *installedPack, c undoCandidate, tz string, now time.Time) string {
	when := " (changed " + changeTime(c.at, tz, now) + ")."
	rows, err := a.loadChangesetRows(ctx, c.id)
	_, op, opErr := a.changesetOperationInPack(ctx, orgID, pack.id, pack.name, c.operation)
	var applied []changesetStoredRow
	for _, row := range rows {
		if row.status == "applied" {
			applied = append(applied, row)
		}
	}
	if err != nil || opErr != nil || len(applied) != 1 {
		return "A change of " + strings.Join(c.refs, ", ") + when
	}
	text := changesetDoneMessage(op, applied, false, changesetUnits(op, pack.inputs))
	return strings.TrimSuffix(text, ".") + when
}

// packHasUndo reports whether a pack declares an undo action.
func (a *API) packHasUndo(ctx context.Context, orgID, packID string) bool {
	rows, err := a.DB.Query(ctx, `
		select d.definition from pack_action_definition d
		 where d.org_id = $1 and d.enabled and exists (
		   select 1 from pack_artifact p join pack_install i on i.id = p.pack_install_id
		    where p.org_id = d.org_id and p.artifact_kind = 'action' and p.target_ref = d.kind and i.pack_id = $2)`, orgID, packID)
	if err != nil {
		return false
	}
	raws, err := pgx.CollectRows(rows, pgx.RowTo[[]byte])
	if err != nil {
		return false
	}
	for _, raw := range raws {
		if def, ok := parseChangesetDefinition(raw); ok && def.role() == adapterChangesetUndo {
			return true
		}
	}
	return false
}
