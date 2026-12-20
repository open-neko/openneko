package webfront

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"net/url"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var errNoCheckNeeded = errors.New("This change does not need a check.")

type recheckFailure struct{ err error }

func (f recheckFailure) Error() string { return f.err.Error() }
func (f recheckFailure) Unwrap() error { return f.err }

// recheckFault marks an error of the database, DeepORG, or the network, so
// that the answer is a plain sentence and the log keeps the detail.
func recheckFault(err error) error {
	var pg *pgconn.PgError
	var connect *pgconn.ConnectError
	var netErr net.Error
	var urlErr *url.Error
	if errors.As(err, &pg) || errors.As(err, &connect) || errors.As(err, &netErr) || errors.As(err, &urlErr) ||
		errors.Is(err, pgx.ErrNoRows) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || pgconn.SafeToRetry(err) {
		return recheckFailure{err}
	}
	return err
}

// recheckChangeset reads each record of a change that needs checking again.
// A row that now shows the requested values becomes applied. The change
// becomes applied when all its rows are, and its undo is then available.
func (a *API) recheckChangeset(ctx context.Context, orgID, requestID string) (*jsObj, error) {
	req, err := a.loadActionRequestRecord(ctx, orgID, requestID)
	if err != nil {
		return nil, recheckFault(err)
	}
	changesetID, _ := req.Payload.vals["changeset_id"].(string)
	var status, operationID, inverseOf string
	err = a.DB.QueryRow(ctx, `select status, operation_id, coalesce(inverse_of_id::text, '') from action_changeset
		where id::text = $1 and org_id = $2 and action_request_id::text = $3`, changesetID, orgID, req.ID).Scan(&status, &operationID, &inverseOf)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && status != "reconcile_required" && status != "partially_applied" {
		return nil, errNoCheckNeeded
	}
	if err != nil {
		return nil, recheckFault(err)
	}
	packID, err := a.actionPackID(ctx, orgID, req.Kind)
	if err != nil {
		return nil, recheckFault(err)
	}
	pack, err := a.loadInstalledPack(ctx, orgID, packID)
	if err != nil {
		return nil, recheckFault(err)
	}
	def, op, err := a.changesetOperationInPack(ctx, orgID, packID, pack.name, operationID)
	if err != nil {
		return nil, err
	}
	rt, err := a.loadChangesetRuntime(ctx, orgID, pack, def)
	if err != nil {
		return nil, recheckFault(err)
	}
	rows, err := a.loadChangesetRows(ctx, changesetID)
	if err != nil {
		return nil, recheckFault(err)
	}
	units := changesetUnits(op, pack.inputs)
	type rowCheck struct {
		id, text   string
		applied    bool
		reconciled any
	}
	var checks []rowCheck
	applied, open := 0, 0
	reason := ""
	for i, row := range rows {
		if row.status == "applied" {
			applied++
		}
		if row.status != "reconcile_required" {
			continue
		}
		reconciled, err := readChangesetEntity(ctx, rt, op, row.path, row.query, row.after)
		if err != nil {
			return nil, recheckFault(err)
		}
		expected, err := deriveChangesetExpected(ctx, rt, op, row.path, changesetExpectedAfterImage(op, row.after))
		if err != nil {
			return nil, recheckFault(err)
		}
		if op.ReadPath != "" && changesetConfirmed(op, reconciled, expected) {
			checks = append(checks, rowCheck{id: row.id, applied: true, reconciled: jsonbArg(reconciled)})
			rows[i].status = "applied"
			applied++
			continue
		}
		text := changesetUnconfirmed(op, changesetSystem(def, rt), row.entityRef, units, reconciled, expected)
		checks = append(checks, rowCheck{id: row.id, text: text, reconciled: jsonbArg(reconciled)})
		if reason == "" {
			reason = text
		}
		open++
	}
	final := status
	switch {
	case applied == len(rows):
		final = "applied"
	case applied > 0:
		final = "partially_applied"
	}
	message := ""
	var patch *jsObj
	if final == "applied" {
		message = changesetDoneMessage(op, rows, def.Adapter.MinimizePreview, units)
		patch = jsObjOf("status", "applied", "applied", float64(applied), "reconcile_required", 0.0)
		if inverseOf == "" && op.Reversible && op.InverseOperation != "" && a.packHasUndo(ctx, orgID, packID) {
			message += " To undo this change, ask in chat."
			patch.set("undo", "Ask to undo this change with the undo action of the pack and this changeset_id.")
		}
		patch.set("message", message)
	}
	err = pgx.BeginFunc(ctx, a.DB, func(tx pgx.Tx) error {
		var current string
		if err := tx.QueryRow(ctx, `select status from action_changeset where id::text = $1 for update`, changesetID).Scan(&current); err != nil {
			return err
		}
		if current != status {
			return errNoCheckNeeded
		}
		for _, c := range checks {
			query := `update action_changeset_row set reconciled_image = $2::jsonb, error = $3, updated_at = now() where id::text = $1 and status = 'reconcile_required'`
			args := []any{c.id, c.reconciled, c.text}
			if c.applied {
				query = `update action_changeset_row set status = 'applied', reconciled_image = $2::jsonb, error = null, finished_at = now(), updated_at = now()
					where id::text = $1 and status = 'reconcile_required'`
				args = args[:2]
			}
			tag, err := tx.Exec(ctx, query, args...)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return errNoCheckNeeded
			}
		}
		if _, err := tx.Exec(ctx, `update action_changeset set status = $2, reconciled_at = now(), updated_at = now() where id::text = $1 and status = $3`,
			changesetID, final, status); err != nil {
			return err
		}
		if patch == nil {
			return nil
		}
		_, err := tx.Exec(ctx, `update action_execution set status = 'succeeded', result = coalesce(result, '{}'::jsonb) || $2::jsonb
			where changeset_id::text = $1 and status = 'reconcile_required'`, changesetID, jsStringify(patch, false))
		return err
	})
	if err != nil {
		return nil, recheckFault(err)
	}
	a.recordAudit(ctx, auditEvent{OrgID: orgID, EntityKind: "action_changeset", EntityID: changesetID, Event: "recheck:" + final,
		Payload: map[string]any{"operation": operationID, "applied": applied, "reconcileRequired": open}})
	if final != "applied" {
		return jsObjOf("status", final, "message", reason), nil
	}
	return jsObjOf("status", "applied", "message", message), nil
}

// actionRequestRecheck answers POST action-requests/{id}/recheck for an
// administrator.
func (a *API) actionRequestRecheck(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	orgID, ok := a.requireAdmin(w, r)
	if !ok {
		return
	}
	id := r.PathValue("actionRequestId")
	if !isUUID(id) {
		sendError(w, http.StatusNotFound, "not found")
		return
	}
	var found bool
	if err := a.DB.QueryRow(ctx, `select exists (select 1 from action_request where org_id = $1 and id::text = $2)`, orgID, id).Scan(&found); err != nil {
		a.fail(w, r, err)
		return
	}
	if !found {
		sendError(w, http.StatusNotFound, "not found")
		return
	}
	out, err := a.recheckChangeset(ctx, orgID, id)
	switch {
	case errors.Is(err, errNoCheckNeeded):
		sendError(w, http.StatusConflict, err.Error())
	case errors.As(err, new(recheckFailure)):
		log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
		sendError(w, http.StatusBadGateway, "OpenNeko could not check this change now. Try again in a few minutes.")
	case err != nil:
		sendError(w, http.StatusBadRequest, err.Error())
	default:
		sendJSON(w, http.StatusOK, out)
	}
}
