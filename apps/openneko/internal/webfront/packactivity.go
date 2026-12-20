package webfront

import (
	"context"
	"encoding/json"
	"time"

	"github.com/open-neko/neko/apps/openneko/internal/packs"
)

// packActivity lists the recent change-sets and handoffs of a pack, and the
// activity a person reads.
func (a *API) packActivity(ctx context.Context, orgID, packID string, controls *packs.Controls) (changesetsOut, handoffsOut []any, activity any, err error) {
	type csRow struct {
		id                string
		domain            string
		operationID       string
		riskClass         int
		status            string
		summary           string
		bulkUUID          *string
		projectedExposure *string
		inverseOfID       *string
		scope             any
		capSnapshot       any
		createdAt         time.Time
		reconciledAt      *time.Time
	}
	var changesets []csRow
	var csIDs []string
	rows, err := a.DB.Query(ctx, `select c.id::text, c.domain, c.operation_id, c.risk_class, c.status, c.summary,
		c.bulk_uuid, c.projected_exposure::text, c.inverse_of_id::text, c.scope::text, c.cap_snapshot::text, c.created_at, c.reconciled_at
		from action_changeset c
		where c.org_id = $1 and c.pack_id = $2
		order by c.created_at desc limit 20`, orgID, packID)
	if err != nil {
		return nil, nil, nil, err
	}
	for rows.Next() {
		var r csRow
		var rawScope, rawSnap []byte
		if err := rows.Scan(&r.id, &r.domain, &r.operationID, &r.riskClass, &r.status, &r.summary,
			&r.bulkUUID, &r.projectedExposure, &r.inverseOfID, &rawScope, &rawSnap, &r.createdAt, &r.reconciledAt); err != nil {
			rows.Close()
			return nil, nil, nil, err
		}
		r.scope, _ = jsParse(rawScope)
		r.capSnapshot, _ = jsParse(rawSnap)
		changesets = append(changesets, r)
		csIDs = append(csIDs, r.id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, nil, err
	}

	rowsByChangeset := map[string][]packs.ActivityRow{}
	imagesByChangeset := map[string][]changesetStoredRow{}
	if len(csIDs) > 0 {
		rows, err = a.DB.Query(ctx, `select changeset_id::text, entity_ref, before_image::text, after_image::text
			from action_changeset_row where changeset_id = any($1::uuid[])`, csIDs)
		if err != nil {
			return nil, nil, nil, err
		}
		for rows.Next() {
			var csID, entityRef string
			var rawBefore, rawAfter []byte
			if err := rows.Scan(&csID, &entityRef, &rawBefore, &rawAfter); err != nil {
				rows.Close()
				return nil, nil, nil, err
			}
			var beforeVal, afterVal any
			_ = json.Unmarshal(rawBefore, &beforeVal)
			_ = json.Unmarshal(rawAfter, &afterVal)
			rowsByChangeset[csID] = append(rowsByChangeset[csID], packs.ActivityRow{EntityRef: entityRef, BeforeImage: beforeVal, AfterImage: afterVal})
			imagesByChangeset[csID] = append(imagesByChangeset[csID], changesetStoredRow{entityRef: entityRef, before: jsonbObj(rawBefore), after: jsonbObj(rawAfter)})
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, nil, nil, err
		}
	}

	type handoffRow struct {
		id          string
		kind        string
		entityRef   string
		status      string
		draft       any
		evidence    any
		draftMap    map[string]any
		evidenceMap map[string]any
		createdAt   time.Time
		completedAt *time.Time
	}
	var handoffs []handoffRow
	rows, err = a.DB.Query(ctx, `select id::text, kind, entity_ref, status, draft::text, evidence::text, created_at, completed_at
		from pack_handoff where org_id = $1 and pack_id = $2 order by created_at desc limit 20`, orgID, packID)
	if err != nil {
		return nil, nil, nil, err
	}
	for rows.Next() {
		var r handoffRow
		var rawDraft, rawEv []byte
		if err := rows.Scan(&r.id, &r.kind, &r.entityRef, &r.status, &rawDraft, &rawEv, &r.createdAt, &r.completedAt); err != nil {
			rows.Close()
			return nil, nil, nil, err
		}
		r.draft, _ = jsParse(rawDraft)
		r.evidence, _ = jsParse(rawEv)
		_ = json.Unmarshal(rawDraft, &r.draftMap)
		_ = json.Unmarshal(rawEv, &r.evidenceMap)
		handoffs = append(handoffs, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, nil, err
	}

	detail := a.changesetDetails(ctx, orgID, packID)
	changesetsOut = make([]any, 0, len(changesets))
	activityChangesets := make([]packs.ActivityChangeset, 0, len(changesets))
	for _, cs := range changesets {
		mode := string(packs.ExecutionModeFor(cs.riskClass))
		createdISO := isoMillis(cs.createdAt)
		var reconciledISO *string
		if cs.reconciledAt != nil {
			s := isoMillis(*cs.reconciledAt)
			reconciledISO = &s
		}
		changesetsOut = append(changesetsOut, jsObjOf(
			"id", cs.id,
			"domain", cs.domain,
			"operationId", cs.operationID,
			"status", cs.status,
			"summary", cs.summary,
			"bulkUuid", nullablePtr(cs.bulkUUID),
			"projectedExposure", nullablePtr(cs.projectedExposure),
			"inverseOfId", nullablePtr(cs.inverseOfID),
			"scope", cs.scope,
			"capSnapshot", cs.capSnapshot,
			"createdAt", createdISO,
			"reconciledAt", nullablePtr(reconciledISO),
			"executionMode", mode,
		))
		var scopeMap, snapMap map[string]any
		if o, ok := cs.scope.(*jsObj); ok {
			scopeMap = o.vals
		}
		if o, ok := cs.capSnapshot.(*jsObj); ok {
			snapMap = o.vals
		}
		activityChangesets = append(activityChangesets, packs.ActivityChangeset{
			ID:            cs.id,
			Domain:        cs.domain,
			OperationID:   cs.operationID,
			ExecutionMode: mode,
			Status:        cs.status,
			Summary:       cs.summary,
			BulkUUID:      cs.bulkUUID,
			InverseOfID:   cs.inverseOfID,
			Scope:         scopeMap,
			CapSnapshot:   snapMap,
			CreatedAt:     createdISO,
			ReconciledAt:  reconciledISO,
			Rows:          rowsByChangeset[cs.id],
			Detail:        detail(cs.operationID, cs.status, imagesByChangeset[cs.id]),
		})
	}

	handoffsOut = make([]any, 0, len(handoffs))
	activityHandoffs := make([]packs.ActivityHandoff, 0, len(handoffs))
	for _, h := range handoffs {
		createdISO := isoMillis(h.createdAt)
		var completedISO *string
		if h.completedAt != nil {
			s := isoMillis(*h.completedAt)
			completedISO = &s
		}
		handoffsOut = append(handoffsOut, jsObjOf(
			"id", h.id,
			"kind", h.kind,
			"entityRef", h.entityRef,
			"status", h.status,
			"draft", h.draft,
			"evidence", h.evidence,
			"createdAt", createdISO,
			"completedAt", nullablePtr(completedISO),
		))
		activityHandoffs = append(activityHandoffs, packs.ActivityHandoff{
			ID:          h.id,
			Kind:        h.kind,
			EntityRef:   h.entityRef,
			Status:      h.status,
			Draft:       h.draftMap,
			Evidence:    h.evidenceMap,
			CreatedAt:   createdISO,
			CompletedAt: completedISO,
		})
	}

	raw, _ := json.Marshal(packs.BuildActivity(controls, activityChangesets, activityHandoffs))
	activity, _ = jsParse(raw)
	return changesetsOut, handoffsOut, activity, nil
}

// changesetDetails gives a function that says in one sentence what a change
// of one row does or did, with the units that its operation declares.
func (a *API) changesetDetails(ctx context.Context, orgID, packID string) func(operation, status string, rows []changesetStoredRow) string {
	none := func(string, string, []changesetStoredRow) string { return "" }
	pack, err := a.loadInstalledPack(ctx, orgID, packID)
	if err != nil {
		return none
	}
	defs, err := a.packChangesetDefinitions(ctx, orgID, packID)
	if err != nil {
		return none
	}
	return func(operation, status string, rows []changesetStoredRow) string {
		if len(rows) != 1 || rows[0].before == nil || rows[0].after == nil {
			return ""
		}
		for i := range defs {
			op, ok := defs[i].Adapter.Operations[operation]
			if !ok || defs[i].Adapter.MinimizePreview {
				continue
			}
			units := changesetUnits(&op, pack.inputs)
			switch status {
			case "applied":
				return changesetDoneMessage(&op, rows, false, units)
			case "pending_approval", "previewed":
				after := changesetExpectedAfterImage(&op, rows[0].after)
				before := changesetProjectBeforeImage(rows[0].before, after)
				entity := plainWords(op.EntityType)
				if entity == "" {
					entity = "record"
				}
				return changeRowSentence(rows[0].entityRef, op.Effect, entity, changesetPartLabel(&op), keyedDiffs(changeDiffs(before, after), units), changeFormat{units, before, after})
			}
			return ""
		}
		return ""
	}
}
