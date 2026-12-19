package webfront

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/open-neko/neko/apps/openneko/internal/packs"
)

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

func (p *packApplyRun) writePackControls(ctx context.Context, tx pgx.Tx, controls *packs.Controls, inputs map[string]any) error {
	caps, scopes := map[string]any{}, any([]any{})
	if p.packID == magentoPackID {
		caps = magentoCapsFromInputs(inputs)
	}
	if p.probes != nil && p.probes.outputs["scopes"] != nil {
		scopes = p.probes.outputs["scopes"]
	}
	scope := packJSON(map[string]any{"stores": scopes})
	for _, control := range controls.Domains {
		enabled := control.DomainEnabled(inputs)
		if _, err := tx.Exec(ctx, `insert into pack_domain_control (org_id, pack_id, domain, risk_class, enabled, auto_execute, caps, scope)
			values ($1, $7, $2, $3, $4, false, $5::jsonb, $6::jsonb)
			on conflict (org_id, pack_id, domain) do update set enabled = excluded.enabled, caps = excluded.caps, scope = excluded.scope, updated_at = now()`,
			p.orgID, control.Domain, control.RiskClass, enabled, packJSON(caps), scope, p.packID); err != nil {
			return err
		}
	}
	for _, c := range controls.Classifications {
		if _, err := tx.Exec(ctx, `insert into pack_attribute_classification (org_id, pack_id, domain, entity_type, attribute, risk_class, category,
			rationale, reviewed, pack_default)
			values ($1, $8, $2, $3, $4, $5, $6, $7, true, true)
			on conflict (org_id, pack_id, domain, entity_type, attribute) do update set risk_class = excluded.risk_class, category = excluded.category,
			rationale = excluded.rationale, reviewed = true, pack_default = true, updated_at = now()`,
			p.orgID, c.Domain, c.EntityType, c.Attribute, c.RiskClass, c.Category, c.Rationale, p.packID); err != nil {
			return err
		}
	}
	return nil
}

func magentoStoreIDs(probes *packProbeResult) any {
	if probes == nil || probes.outputs["storeIds"] == nil {
		return []any{}
	}
	return probes.outputs["storeIds"]
}

func magentoMetricRuntime(inputs map[string]any, probes *packProbeResult) map[string]any {
	return map[string]any{
		"storeIds": magentoStoreIDs(probes), "windowDays": 30, "staleAfterSeconds": 2 * 60 * 60, "agedAfterSeconds": 2 * 24 * 60 * 60,
		"stockThreshold": 5, "currency": packString(nullishOr(inputs["magento.base_currency"], "USD")),
		"timezone": packString(nullishOr(inputs["magento.timezone"], "UTC")),
	}
}

func magentoWatcherVariables(probes *packProbeResult) map[string]any {
	return map[string]any{
		"from":        map[string]any{"kind": "seconds_ago", "seconds": 30 * 24 * 60 * 60},
		"to":          map[string]any{"kind": "now"},
		"staleBefore": map[string]any{"kind": "seconds_ago", "seconds": 2 * 60 * 60},
		"olderThan":   map[string]any{"kind": "seconds_ago", "seconds": 2 * 24 * 60 * 60},
		"storeIds":    map[string]any{"kind": "literal", "value": magentoStoreIDs(probes)},
		"threshold":   map[string]any{"kind": "literal", "value": 5},
	}
}
