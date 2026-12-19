package webfront

import (
	"context"
	"encoding/json"
	"time"

	"github.com/open-neko/neko/apps/openneko/internal/packs"
)

// packActivity lists the recent change-sets and handoffs of a pack, and the
// activity a person reads. A change-set belongs to the pack through its
// action request; one with no request belongs to it by its domain.
func (a *API) packActivity(ctx context.Context, orgID, packID string, controls *packs.Controls) (changesetsOut, handoffsOut []any, activity any, err error) {
	var domains []string
	if controls != nil {
		for _, d := range controls.Domains {
			domains = append(domains, d.Domain)
		}
	}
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
		where c.org_id = $1 and (exists (
			select 1 from action_request r
			  join pack_artifact p on p.org_id = r.org_id and p.artifact_kind = 'action' and p.target_ref = r.kind
			  join pack_install i on i.id = p.pack_install_id
			 where r.id = c.action_request_id and i.pack_id = $2)
			or (c.action_request_id is null and c.domain = any($3::text[])))
		order by c.created_at desc limit 20`, orgID, packID, domains)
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
