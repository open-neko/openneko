package webfront

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/open-neko/neko/apps/openneko/internal/gjconfig"
	"github.com/open-neko/neko/apps/openneko/internal/packs"
)

var magentoHTTPClient = http.DefaultClient

func magentoInputFrom(bundle *packs.Bundle, inputs *jsObj, secretValues map[string]string) (magentoPreflightInput, error) {
	limits, err := packDatabaseSourceLimits(bundle)
	if err != nil {
		return magentoPreflightInput{}, err
	}
	return magentoPreflightInput{
		readTables:       limits.tables,
		host:             jsValueString(inputs.vals["database.host"]),
		port:             jsToNumber(inputs.vals["database.port"]),
		database:         jsValueString(inputs.vals["database.name"]),
		username:         secretValues["database.analytics_username"],
		password:         secretValues["database.analytics_password"],
		tablePrefix:      jsValueString(nullishOr(inputs.vals["magento.table_prefix"], "")),
		baseURL:          jsValueString(inputs.vals["magento.base_url"]),
		storeCode:        jsValueString(nullishOr(inputs.vals["magento.store_code"], "all")),
		integrationToken: secretValues["magento.integration_token"],
		customersEnabled: packTruthy(inputs.vals["magento.customers_enabled"]),
	}, nil
}

func magentoV2OperationExposure(bundle *packs.Bundle) (map[string]any, error) {
	operations := map[string]any{}
	for _, art := range bundle.Artifacts {
		if art.Kind != packs.KindAction {
			continue
		}
		adapter, ok := art.Record()["adapter"].(map[string]any)
		if !ok || adapter["kind"] != "magento_changeset" && adapter["kind"] != "magento_governed_operation" {
			continue
		}
		declared, ok := adapter["operations"].(map[string]any)
		if !ok {
			continue
		}
		for _, key := range mapKeysOf(declared) {
			value, ok := declared[key].(map[string]any)
			if !ok {
				continue
			}
			operationID, root := "", ""
			if v, ok := value["operationId"]; ok && v != nil {
				operationID = packString(v)
			}
			if v, ok := value["mutationRoot"]; ok && v != nil {
				root = packString(v)
			}
			exposeAs := strings.TrimPrefix(root, "magento_operator_v2_")
			if operationID == "" || root == "" || exposeAs == root {
				name := operationID
				if name == "" {
					name = "<unknown>"
				}
				return nil, fmt.Errorf("Magento operation %s has an invalid V2 mutation root", name)
			}
			roles := []any{"magento_sensitive_executor"}
			if jsToNumber(value["defaultClass"]) == 2 {
				roles = []any{"magento_ops_executor", "magento_sensitive_executor"}
			}
			next := map[string]any{"expose_mutation": true, "allowed_roles": roles, "expose_as": exposeAs}
			if current, ok := operations[operationID]; ok {
				a, err1 := packs.CanonicalHash(current)
				b, err2 := packs.CanonicalHash(next)
				if err1 != nil || err2 != nil || a != b {
					return nil, fmt.Errorf("Magento operation %s has conflicting V2 exposure", operationID)
				}
			}
			operations[operationID] = next
		}
	}
	return operations, nil
}

func magentoGraphjinUpdate(inputs map[string]any, secretValues map[string]string, preflight *magentoPreflightResult,
	bundle *packs.Bundle, retired []string) (map[string]any, error) {
	exposure, err := magentoV2OperationExposure(bundle)
	if err != nil {
		return nil, err
	}
	limits, err := packDatabaseSourceLimits(bundle)
	if err != nil {
		return nil, err
	}
	prefix, err := limits.prefix(inputs)
	if err != nil {
		return nil, err
	}
	token := secretValues["magento.integration_token"]
	write := token != ""
	spec := func(operations map[string]any) map[string]any {
		out := map[string]any{"base_url": packString(inputs["magento.base_url"]), "operations": operations}
		if write {
			out["auth"] = map[string]any{"scheme": "bearer", "token": token}
		}
		return out
	}
	access := func(allowed bool) string {
		if allowed {
			return "authenticated"
		}
		return "blocked"
	}
	analytics := map[string]any{
		"name": "magento_analytics", "kind": "database", "default": false, "type": preflight.databaseType,
		"host": packString(inputs["database.host"]), "port": jsNumberValue(inputs["database.port"]),
		"dbname": packString(inputs["database.name"]), "read_only": true, "analytics_mode": true,
		"capabilities": map[string]any{"data.read": true, "data.write": false, "schema.read": true, "schema.write": false},
		"access":       map[string]any{"read": "authenticated", "write": "blocked", "delete": "blocked", "blocked_tables": slices.Clone(preflight.blockedTables)},
	}
	if v, ok := secretValues["database.analytics_username"]; ok {
		analytics["user"] = v
	}
	if v, ok := secretValues["database.analytics_password"]; ok {
		analytics["password"] = v
	}
	update := map[string]any{
		"roles": []any{
			map[string]any{"name": "magento_ops_executor", "comment": "Short-lived Magento executor for approved automations"},
			map[string]any{"name": "magento_sensitive_executor", "comment": "Short-lived Magento executor minted after administrator approval"},
		},
		"update_sources": []any{analytics, map[string]any{
			"name": "magento_operator", "kind": "api", "default": false, "specs_dir": gjconfig.RuntimeSpecsDir(),
			"specs": map[string]any{
				"magento-operator-v1": spec(map[string]any{"magentoAddInternalOrderComment": map[string]any{"expose_mutation": false, "allowed_roles": []any{}}}),
				"magento-operator-v2": spec(exposure),
			},
			"read_only":    !write,
			"capabilities": map[string]any{"api.read": true, "api.write": write, "api.delete": write},
			"access":       map[string]any{"read": "authenticated", "write": access(write), "delete": access(write)},
		}},
		"tables":        limits.graphjinTables(prefix, preflight.availableTables),
		"relationships": packSourceRelationships(bundle, limits.source, preflight.availableTables),
	}
	if len(retired) > 0 {
		patches := []any{}
		for _, name := range retired {
			patches = append(patches, map[string]any{"name": name, "read_only": true,
				"access": map[string]any{"read": "blocked", "write": "blocked", "delete": "blocked"}})
		}
		update["source_patches"] = patches
	}
	return update, nil
}

func magentoCapsFromInputs(inputs map[string]any) map[string]any {
	return map[string]any{
		"maxRowsPerChangeset":  jsNumberValue(inputs["magento.max_rows_per_changeset"]),
		"maxPriceDeltaPercent": jsNumberValue(inputs["magento.max_price_delta_percent"]),
		"maxDiscountPercent":   jsNumberValue(inputs["magento.max_discount_percent"]),
		"maxCouponCount":       jsNumberValue(inputs["magento.max_coupon_count"]),
		"maxProjectedExposure": jsNumberValue(inputs["magento.max_projected_exposure"]),
		"maxDailyAutoActions":  jsNumberValue(inputs["magento.max_daily_auto_actions"]),
		"maxStoreCredit":       50,
		"minPromotionDays":     1,
		"skuCooldownSeconds":   jsNumberValue(inputs["magento.sku_cooldown_seconds"]),
	}
}

func (p *packApplyRun) writeMagentoControls(ctx context.Context, tx pgx.Tx, controls *packs.Controls, inputs map[string]any, preflight *magentoPreflightResult) error {
	if controls == nil {
		return errors.New("the pack declares no controls")
	}
	caps := packJSON(magentoCapsFromInputs(inputs))
	scope := packJSON(map[string]any{"stores": preflight.scopes})
	for _, control := range controls.Domains {
		enabled := control.DomainEnabled(inputs)
		if _, err := tx.Exec(ctx, `insert into pack_domain_control (org_id, pack_id, domain, risk_class, enabled, auto_execute, caps, scope)
			values ($1, $7, $2, $3, $4, false, $5::jsonb, $6::jsonb)
			on conflict (org_id, pack_id, domain) do update set enabled = excluded.enabled, caps = excluded.caps, scope = excluded.scope, updated_at = now()`,
			p.orgID, control.Domain, control.RiskClass, enabled, caps, scope, magentoPackID); err != nil {
			return err
		}
	}
	for _, c := range controls.Classifications {
		if _, err := tx.Exec(ctx, `insert into pack_attribute_classification (org_id, pack_id, domain, entity_type, attribute, risk_class, category,
			rationale, reviewed, pack_default)
			values ($1, $8, $2, $3, $4, $5, $6, $7, true, true)
			on conflict (org_id, pack_id, domain, entity_type, attribute) do update set risk_class = excluded.risk_class, category = excluded.category,
			rationale = excluded.rationale, reviewed = true, pack_default = true, updated_at = now()`,
			p.orgID, c.Domain, c.EntityType, c.Attribute, c.RiskClass, c.Category, c.Rationale, magentoPackID); err != nil {
			return err
		}
	}
	return nil
}

func magentoMetricRuntime(inputs map[string]any, preflight *magentoPreflightResult) map[string]any {
	return map[string]any{
		"storeIds": preflight.storeIDs, "windowDays": 30, "staleAfterSeconds": 2 * 60 * 60, "agedAfterSeconds": 2 * 24 * 60 * 60,
		"stockThreshold": 5, "currency": packString(nullishOr(inputs["magento.base_currency"], "USD")),
		"timezone": packString(nullishOr(inputs["magento.timezone"], "UTC")),
	}
}

func magentoWatcherVariables(preflight *magentoPreflightResult) map[string]any {
	return map[string]any{
		"from":        map[string]any{"kind": "seconds_ago", "seconds": 30 * 24 * 60 * 60},
		"to":          map[string]any{"kind": "now"},
		"staleBefore": map[string]any{"kind": "seconds_ago", "seconds": 2 * 60 * 60},
		"olderThan":   map[string]any{"kind": "seconds_ago", "seconds": 2 * 24 * 60 * 60},
		"storeIds":    map[string]any{"kind": "literal", "value": preflight.storeIDs},
		"threshold":   map[string]any{"kind": "literal", "value": 5},
	}
}

func magentoActionReason(value map[string]any, preflight *magentoPreflightResult) string {
	adapter, _ := value["adapter"].(map[string]any)
	if k := adapter["kind"]; k == "graphjin_api_operation" || k == "magento_financial_handoff" {
		return "ready"
	}
	if preflight == nil {
		return "unsupported_adapter"
	}
	readiness, _ := value["readiness"].(map[string]any)
	if reason, ok := preflight.operatorDomains[packStringOr(readiness["domain"])]; ok {
		return reason
	}
	return preflight.operatorReadiness
}

// magentoArtifactReadiness keeps Node's text, "undefined" included, for a
// domain that the preflight did not probe.
func magentoArtifactReadiness(art packs.Artifact, preflight *magentoPreflightResult) (string, any) {
	operator := art.Key == "source.magento_operator" || art.Kind == packs.KindSpec || art.Kind == packs.KindAction ||
		art.Kind == packs.KindSavedQuery && strings.HasPrefix(path.Base(art.Path), "action_")
	if !operator {
		return "ready", nil
	}
	domain, reason := "", ""
	var adapter map[string]any
	if art.Kind == packs.KindAction {
		value := art.Record()
		readiness, _ := value["readiness"].(map[string]any)
		domain = packStringOr(readiness["domain"])
		adapter, _ = value["adapter"].(map[string]any)
	}
	switch {
	case adapter["kind"] == "magento_financial_handoff":
		reason = "ready"
	case domain != "":
		var ok bool
		if reason, ok = preflight.operatorDomains[domain]; !ok {
			reason = "undefined"
		}
	default:
		reason = preflight.operatorReadiness
	}
	readiness := "ready"
	if reason != "ready" {
		readiness = "blocked"
	}
	return readiness, "operator:" + cmpOr(domain, "operator") + ":" + reason
}
