package webfront

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
)

var errNoCheckNeeded = errors.New("This change does not need a check.")

// recheckChangeset reads each record of a change that needs checking again.
// A row that now shows the requested values becomes applied. The change
// becomes applied when all its rows are, and its undo is then available.
func (a *API) recheckChangeset(ctx context.Context, orgID, requestID string) (*jsObj, error) {
	req, err := a.loadActionRequestRecord(ctx, orgID, requestID)
	if err != nil {
		return nil, err
	}
	changesetID, _ := req.Payload.vals["changeset_id"].(string)
	var status, operationID, inverseOf string
	err = a.DB.QueryRow(ctx, `select status, operation_id, coalesce(inverse_of_id::text, '') from action_changeset
		where id::text = $1 and org_id = $2 and action_request_id::text = $3`, changesetID, orgID, req.ID).Scan(&status, &operationID, &inverseOf)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && status != "reconcile_required" && status != "partially_applied" {
		return nil, errNoCheckNeeded
	}
	if err != nil {
		return nil, err
	}
	packID, err := a.actionPackID(ctx, orgID, req.Kind)
	if err != nil {
		return nil, err
	}
	pack, err := a.loadInstalledPack(ctx, orgID, packID)
	if err != nil {
		return nil, err
	}
	def, op, err := a.changesetOperationInPack(ctx, orgID, packID, pack.name, operationID)
	if err != nil {
		return nil, err
	}
	rt, err := a.loadChangesetRuntime(ctx, orgID, pack, def)
	if err != nil {
		return nil, err
	}
	rows, err := a.loadChangesetRows(ctx, changesetID)
	if err != nil {
		return nil, err
	}
	units := changesetUnits(op, pack.inputs)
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
			return nil, err
		}
		expected, err := deriveChangesetExpected(ctx, rt, op, row.path, changesetExpectedAfterImage(op, row.after))
		if err != nil {
			return nil, err
		}
		if op.ReadPath != "" && changesetConfirmed(op, reconciled, expected) {
			if err := a.setChangesetRow(ctx, row.id, `status = 'applied', reconciled_image = $2::jsonb, error = null, finished_at = now()`, jsonbArg(reconciled)); err != nil {
				return nil, err
			}
			rows[i].status = "applied"
			applied++
			continue
		}
		text := changesetUnconfirmed(op, changesetSystem(def, rt), row.entityRef, units, reconciled, expected)
		if err := a.setChangesetRow(ctx, row.id, `reconciled_image = $2::jsonb, error = $3`, jsonbArg(reconciled), text); err != nil {
			return nil, err
		}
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
	if _, err := a.DB.Exec(ctx, `update action_changeset set status = $2, reconciled_at = now(), updated_at = now() where id::text = $1`, changesetID, final); err != nil {
		return nil, err
	}
	a.recordAudit(ctx, auditEvent{OrgID: orgID, EntityKind: "action_changeset", EntityID: changesetID, Event: "recheck:" + final,
		Payload: map[string]any{"operation": operationID, "applied": applied, "reconcileRequired": open}})
	if final != "applied" {
		return jsObjOf("status", final, "message", reason), nil
	}
	message := changesetDoneMessage(op, rows, def.Adapter.MinimizePreview, units)
	patch := jsObjOf("status", "applied", "applied", float64(applied), "reconcile_required", 0.0)
	if inverseOf == "" && op.Reversible && op.InverseOperation != "" && a.packHasUndo(ctx, orgID, packID) {
		message += " You can undo this change."
		patch.set("undo", "Ask to undo this change with the undo action of the pack and this changeset_id.")
	}
	patch.set("message", message)
	if _, err := a.DB.Exec(ctx, `update action_execution set status = 'succeeded', result = coalesce(result, '{}'::jsonb) || $2::jsonb
		where changeset_id::text = $1 and status = 'reconcile_required'`, changesetID, jsStringify(patch, false)); err != nil {
		return nil, err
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
	case err != nil:
		sendError(w, http.StatusBadRequest, err.Error())
	default:
		sendJSON(w, http.StatusOK, out)
	}
}
