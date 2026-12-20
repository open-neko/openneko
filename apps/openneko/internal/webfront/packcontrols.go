package webfront

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/open-neko/neko/apps/openneko/internal/packs"
)

// packActionKinds is the set of action kinds that the pack declares.
func packActionKinds(bundle *packs.Bundle) map[string]bool {
	kinds := map[string]bool{}
	for _, art := range bundle.Artifacts {
		if art.Kind == packs.KindAction {
			if kind, ok := art.Record()["kind"].(string); ok {
				kinds[kind] = true
			}
		}
	}
	return kinds
}

func (a *API) readPackControls(ctx context.Context, orgID, packID string) (*jsObj, error) {
	bundle, err := packBundle(orgID, packID, "")
	if err != nil {
		return nil, err
	}
	type controlRow struct {
		domain      string
		riskClass   int
		enabled     bool
		autoExecute bool
		caps        any
		scope       any
		updatedAt   time.Time
	}
	var controls []controlRow
	rows, err := a.DB.Query(ctx, `select domain, risk_class, enabled, auto_execute, caps::text, scope::text, updated_at
		from pack_domain_control where org_id = $1 and pack_id = $2 order by domain`, orgID, packID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var r controlRow
		var rawCaps, rawScope []byte
		if err := rows.Scan(&r.domain, &r.riskClass, &r.enabled, &r.autoExecute, &rawCaps, &rawScope, &r.updatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		r.caps, _ = jsParse(rawCaps)
		r.scope, _ = jsParse(rawScope)
		controls = append(controls, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	type ruleRow struct {
		id              string
		name            string
		instruction     string
		domain          string
		actionKind      string
		compiledPolicy  any
		dailyCap        int
		cooldownSeconds int
		enabled         bool
		suspendedReason *string
		lastFiredAt     *time.Time
	}
	var rules []ruleRow
	rows, err = a.DB.Query(ctx, `select id::text, name, instruction, domain, action_kind, compiled_policy::text,
		daily_cap, cooldown_seconds, enabled, suspended_reason, last_fired_at
		from pack_auto_rule where org_id = $1 and pack_id = $2 order by updated_at desc`, orgID, packID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var r ruleRow
		var rawPolicy []byte
		if err := rows.Scan(&r.id, &r.name, &r.instruction, &r.domain, &r.actionKind, &rawPolicy,
			&r.dailyCap, &r.cooldownSeconds, &r.enabled, &r.suspendedReason, &r.lastFiredAt); err != nil {
			rows.Close()
			return nil, err
		}
		r.compiledPolicy, _ = jsParse(rawPolicy)
		rules = append(rules, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	changesetsOut, handoffsOut, activity, err := a.packActivity(ctx, orgID, packID, bundle.Controls)
	if err != nil {
		return nil, err
	}

	type defRow struct {
		definition *jsObj
		readiness  string
		reason     *string
	}
	var actionDefs []defRow
	declaredKinds := packActionKinds(bundle)
	rows, err = a.DB.Query(ctx, `select kind, definition::text, readiness, readiness_reason
		from pack_action_definition where org_id = $1 and enabled = true order by kind`, orgID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var r defRow
		var kind string
		var rawDef []byte
		if err := rows.Scan(&kind, &rawDef, &r.readiness, &r.reason); err != nil {
			rows.Close()
			return nil, err
		}
		if !declaredKinds[kind] {
			continue
		}
		parsed, _ := jsParse(rawDef)
		r.definition, _ = parsed.(*jsObj)
		if r.definition == nil {
			r.definition = &jsObj{vals: map[string]any{}}
		}
		actionDefs = append(actionDefs, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	type domainReadiness struct {
		readiness string
		reason    *string
	}
	readinessByDomain := map[string]domainReadiness{}
	ruleActions := map[string]string{}
	handoffKinds := []any{}
	for _, action := range actionDefs {
		adapter, ok := action.definition.vals["adapter"].(*jsObj)
		if !ok {
			continue
		}
		operations := 0
		if ops, ok := adapter.vals["operations"].(*jsObj); ok {
			operations = len(ops.vals)
		}
		role := adapterRole(jsStringOrEmpty(adapter.vals["kind"]), operations)
		if role == adapterHandoff {
			for _, kind := range jsArray(adapter.vals["handoffKinds"]) {
				if k, ok := kind.(string); ok && !slices.Contains(handoffKinds, any(k)) {
					handoffKinds = append(handoffKinds, k)
				}
			}
			continue
		}
		domain := jsStringOrEmpty(action.definition.vals["domain"])
		if _, exists := ruleActions[domain]; !exists && role == adapterChangeset {
			ruleActions[domain] = jsStringOrEmpty(action.definition.vals["kind"])
		}
		if _, exists := readinessByDomain[domain]; !exists || action.readiness == "blocked" {
			readinessByDomain[domain] = domainReadiness{readiness: action.readiness, reason: action.reason}
		}
	}

	operations := []any{}
	for _, action := range actionDefs {
		domain := jsStringOrEmpty(action.definition.vals["domain"])
		adapter, ok := action.definition.vals["adapter"].(*jsObj)
		if !ok {
			continue
		}
		declared, ok := adapter.vals["operations"].(*jsObj)
		if !ok {
			continue
		}
		for _, name := range declared.ordered() {
			op, ok := declared.vals[name].(*jsObj)
			if !ok {
				continue
			}
			defClass := int(jsLooseNumber(op.vals["defaultClass"]))
			resultMode := "sync"
			if op.vals["resultMode"] != nil {
				resultMode = jsStringOf(op.vals["resultMode"])
			}
			operations = append(operations, jsObjOf(
				"name", name,
				"domain", domain,
				"operationId", jsStringOrEmpty(op.vals["operationId"]),
				"executionMode", string(packs.ExecutionModeFor(defClass)),
				"reversible", packTruthy(op.vals["reversible"]),
				"resultMode", resultMode,
			))
		}
	}

	controlsOut := make([]any, 0, len(controls))
	for _, c := range controls {
		dr, hasDR := readinessByDomain[c.domain]
		readiness := "blocked"
		var reason any = "change_access_unavailable"
		readinessMsg := bundle.Controls.ReadinessDetail("")
		if hasDR {
			readiness = dr.readiness
			reason = nullablePtr(dr.reason)
			rStr := ""
			if dr.reason != nil {
				rStr = *dr.reason
			}
			readinessMsg = bundle.Controls.ReadinessDetail(rStr)
		}
		var ruleAction any
		if kind, ok := ruleActions[c.domain]; ok {
			ruleAction = kind
		}
		controlsOut = append(controlsOut, jsObjOf(
			"domain", c.domain,
			"automationEligible", c.riskClass == 2,
			"enabled", c.enabled,
			"autoExecute", c.autoExecute,
			"caps", c.caps,
			"scope", c.scope,
			"readiness", readiness,
			"readinessReason", reason,
			"readinessMessage", readinessMsg,
			"ruleAction", ruleAction,
			"updatedAt", isoMillis(c.updatedAt),
		))
	}

	rulesOut := make([]any, 0, len(rules))
	for _, r := range rules {
		var policyMap any
		if o, ok := r.compiledPolicy.(*jsObj); ok {
			policyMap = o.vals
		}
		rulesOut = append(rulesOut, jsObjOf(
			"id", r.id,
			"name", r.name,
			"instruction", r.instruction,
			"domain", r.domain,
			"actionKind", r.actionKind,
			"compiledPolicy", r.compiledPolicy,
			"dailyCap", r.dailyCap,
			"cooldownSeconds", r.cooldownSeconds,
			"enabled", r.enabled,
			"suspendedReason", nullablePtr(r.suspendedReason),
			"lastFiredAt", timeOrNull(r.lastFiredAt),
			"isTest", packs.IsTestRule(r.name, policyMap),
		))
	}

	areas := map[string]string{}
	if bundle.Controls != nil && bundle.Controls.Activity != nil && bundle.Controls.Activity.Areas != nil {
		areas = bundle.Controls.Activity.Areas
	}
	return jsObjOf(
		"pack", jsObjOf("id", packID, "name", bundle.Manifest.Metadata.Name),
		"page", jsValueOf(bundle.Page.Declaration()),
		"areas", jsValueOf(areas),
		"controls", controlsOut,
		"rules", rulesOut,
		"changesets", changesetsOut,
		"handoffs", handoffsOut,
		"activity", activity,
		"operations", operations,
		"handoffOnly", jsObjOf(
			"executePath", false,
			"handoffKinds", handoffKinds,
		),
	), nil
}

func (a *API) updatePackControls(ctx context.Context, orgID, packID string, input *jsObj) (*jsObj, error) {
	action := jsStringOrEmpty(input.vals["action"])
	var actorUserID *string
	if s, ok := input.vals["actorUserId"].(string); ok {
		actorUserID = &s
	}

	bundle, err := packBundle(orgID, packID, "")
	if err != nil {
		return nil, err
	}
	packName := bundle.Manifest.Metadata.Name
	controls := bundle.Controls
	declaredCaps := controls.DefaultCaps()
	var declaredDomains []string
	if controls != nil {
		for _, d := range controls.Domains {
			declaredDomains = append(declaredDomains, d.Domain)
		}
	}
	switch action {
	case "update_domain":
		domain := jsStringOrEmpty(input.vals["domain"])
		if !slices.Contains(declaredDomains, domain) {
			return nil, fmt.Errorf("unknown %s change domain", packName)
		}
		var riskClass int
		var enabled, autoExecute bool
		var rawCaps []byte
		err := a.DB.QueryRow(ctx, `select risk_class, enabled, auto_execute, caps::text
			from pack_domain_control where org_id = $1 and pack_id = $3 and domain = $2 limit 1`, orgID, domain, packID).
			Scan(&riskClass, &enabled, &autoExecute, &rawCaps)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("%s %s control is not installed", packName, domain)
		}
		if err != nil {
			return nil, err
		}
		if b, ok := input.vals["enabled"].(bool); ok {
			enabled = b
		}
		if b, ok := input.vals["autoExecute"].(bool); ok {
			if b && riskClass != 2 {
				return nil, fmt.Errorf("Automatic execution is not available for this %s domain", packName)
			}
			autoExecute = b
		}
		capsVal, _ := jsParse(rawCaps)
		capsObj := jsSpread(capsVal)
		if inCaps, exists := input.vals["caps"]; exists && inCaps != nil {
			inCapsObj, ok := inCaps.(*jsObj)
			if !ok {
				return nil, fmt.Errorf("%s caps must be an object", packName)
			}
			for _, key := range inCapsObj.ordered() {
				if _, ok := declaredCaps[key]; !ok {
					return nil, fmt.Errorf("unknown %s cap %s", packName, key)
				}
				num := jsLooseNumber(inCapsObj.vals[key])
				if math.IsNaN(num) || math.IsInf(num, 0) || num < 0 {
					return nil, fmt.Errorf("%s cap %s must be non-negative", packName, key)
				}
				capsObj.set(key, num)
			}
		}
		if _, err := a.DB.Exec(ctx, `update pack_domain_control
			set enabled = $3, auto_execute = $4, caps = $5::jsonb, updated_by_user_id = $6, updated_at = now()
			where org_id = $1 and pack_id = $7 and domain = $2`,
			orgID, domain, enabled, autoExecute, jsStringify(capsObj, false), actorUserID, packID); err != nil {
			return nil, err
		}

	case "create_rule":
		var name, instruction, actionKind string
		if s, ok := input.vals["name"].(string); ok {
			name = jsTrim(s)
		}
		if s, ok := input.vals["instruction"].(string); ok {
			instruction = jsTrim(s)
		}
		domain := jsStringOrEmpty(input.vals["domain"])
		if s, ok := input.vals["actionKind"].(string); ok {
			actionKind = jsTrim(s)
		}
		policySource := "admin_plain_language"
		if input.vals["source"] == "acceptance_test" {
			policySource = "acceptance_test"
		}
		dailyCap := jsLooseNumber(input.vals["dailyCap"])
		cooldownRaw := any(float64(0))
		if v, exists := input.vals["cooldownSeconds"]; exists && v != nil {
			cooldownRaw = v
		}
		cooldownSeconds := jsLooseNumber(cooldownRaw)
		if name == "" || utf16Len(name) > 120 || instruction == "" || utf16Len(instruction) > 1000 {
			return nil, fmt.Errorf("%s automatic rule needs a concise name and instruction", packName)
		}
		if !isSafeInteger(dailyCap) || dailyCap < 1 || !isSafeInteger(cooldownSeconds) || cooldownSeconds < 0 {
			return nil, fmt.Errorf("%s automatic rule caps are invalid", packName)
		}
		var ctrlEnabled, ctrlAuto bool
		var ctrlRisk int
		var rawCaps []byte
		err := a.DB.QueryRow(ctx, `select enabled, auto_execute, risk_class, caps::text
			from pack_domain_control where org_id = $1 and pack_id = $3 and domain = $2 limit 1`, orgID, domain, packID).
			Scan(&ctrlEnabled, &ctrlAuto, &ctrlRisk, &rawCaps)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && (!ctrlEnabled || !ctrlAuto || ctrlRisk != 2)) {
			return nil, fmt.Errorf("%s %s automatic execution is not enabled", packName, domain)
		}
		if err != nil {
			return nil, err
		}
		notInDomain := fmt.Errorf("%s automatic rule action does not belong to this domain", packName)
		if !packActionKinds(bundle)[actionKind] {
			return nil, notInDomain
		}
		var rawDef []byte
		err = a.DB.QueryRow(ctx, `select definition::text from pack_action_definition
			where org_id = $1 and kind = $2 and enabled = true limit 1`, orgID, actionKind).Scan(&rawDef)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, notInDomain
		}
		if err != nil {
			return nil, err
		}
		defVal, _ := jsParse(rawDef)
		defObj, _ := defVal.(*jsObj)
		if defObj == nil || jsStringOrEmpty(defObj.vals["domain"]) != domain {
			return nil, notInDomain
		}
		capsVal, _ := jsParse(rawCaps)
		var controlDailyCap float64
		if capsObj, ok := capsVal.(*jsObj); ok && controls != nil && controls.AutoRules != nil {
			if v := capsObj.vals[controls.AutoRules.DailyCap]; v != nil {
				controlDailyCap = jsLooseNumber(v)
			}
		}
		if controlDailyCap > 0 && dailyCap > controlDailyCap {
			return nil, fmt.Errorf("Rule daily cap exceeds the domain ceiling of %s", jsNumberText(controlDailyCap))
		}
		compiledPolicy := jsObjOf(
			"version", 1,
			"source", policySource,
			"condition", "watcher_finding",
			"dailyCap", int(dailyCap),
			"cooldownSeconds", int(cooldownSeconds),
		)
		ruleEnabled := packTruthy(input.vals["enabled"])
		if _, err := a.DB.Exec(ctx, `insert into pack_auto_rule
			(org_id, pack_id, name, instruction, domain, action_kind, compiled_policy, daily_cap, cooldown_seconds, enabled, created_by_user_id)
			values ($1, $11, $2, $3, $4, $5, $6::jsonb, $7, $8, $9, $10)
			on conflict (org_id, pack_id, name) do update set
				instruction = excluded.instruction,
				domain = excluded.domain,
				action_kind = excluded.action_kind,
				compiled_policy = excluded.compiled_policy,
				daily_cap = excluded.daily_cap,
				cooldown_seconds = excluded.cooldown_seconds,
				enabled = excluded.enabled,
				suspended_reason = null,
				updated_at = now()`,
			orgID, name, instruction, domain, actionKind, jsStringify(compiledPolicy, false),
			int(dailyCap), int(cooldownSeconds), ruleEnabled, actorUserID, packID); err != nil {
			return nil, err
		}

	case "set_rule_status":
		ruleID, _ := input.vals["ruleId"].(string)
		ruleEnabled, okEnabled := input.vals["enabled"].(bool)
		if ruleID == "" || !okEnabled {
			return nil, fmt.Errorf("%s rule status needs ruleId and enabled", packName)
		}
		var suspended *string
		if !ruleEnabled {
			s := "suspended_by_admin"
			suspended = &s
		}
		if _, err := a.DB.Exec(ctx, `update pack_auto_rule
			set enabled = $3, suspended_reason = $4, updated_at = now()
			where id::text = $1 and org_id = $2 and pack_id = $5`, ruleID, orgID, ruleEnabled, suspended, packID); err != nil {
			return nil, err
		}

	default:
		return nil, fmt.Errorf("unknown %s controls action", packName)
	}

	return a.readPackControls(ctx, orgID, packID)
}
