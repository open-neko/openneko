package webfront

import (
	"os"
	"testing"
)

func TestPackControlsMigrationCopiesTheMagentoRows(t *testing.T) {
	_, db := memoryFront(t)
	ctx := t.Context()
	seed(t, db, `insert into magento_store_control (org_id, domain, risk_class, enabled, auto_execute, caps, scope, updated_by_user_id)
		values ('org', 'catalog', 2, true, true, '{"maxRowsPerChangeset":50}'::jsonb, '{"stores":[1]}'::jsonb, 'admin')`)
	seed(t, db, `insert into magento_attribute_classification (id, org_id, domain, entity_type, attribute, risk_class, category, rationale, reviewed, pack_default)
		values ('71111111-1111-4111-8111-111111111111', 'org', 'catalog', 'product', 'cost', 1, 'financial', 'Margin', false, false)`)
	seed(t, db, `insert into magento_auto_rule (id, org_id, name, instruction, domain, action_kind, compiled_policy, daily_cap, cooldown_seconds, enabled, suspended_reason)
		values ('72222222-2222-4222-8222-222222222222', 'org', 'rename', 'Rename', 'catalog', 'magento.manage_catalog', '{"a":1}'::jsonb, 3, 60, false, 'daily_cap_exhausted')`)
	seed(t, db, `insert into magento_financial_handoff (id, org_id, kind, entity_ref, status, draft, evidence)
		values ('73333333-3333-4333-8333-333333333333', 'org', 'online_refund', 'order:1', 'ready_for_human', '{"amount":10}'::jsonb, '{"memo":"draft"}'::jsonb)`)

	sql, err := os.ReadFile("../../assets/migrations/0180_pack_controls.sql")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := db.Exec(ctx, string(sql)); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct{ query, want string }{
		{`select string_agg(pack_id || '|' || domain || '|' || risk_class || '|' || enabled || '|' || auto_execute || '|' || caps::text || '|' || scope::text || '|' || updated_by_user_id, ',')
			from pack_domain_control where org_id = 'org'`, `magento|catalog|2|true|true|{"maxRowsPerChangeset": 50}|{"stores": [1]}|admin`},
		{`select string_agg(id::text || '|' || pack_id || '|' || domain || '|' || entity_type || '|' || attribute || '|' || risk_class || '|' || category || '|' || rationale || '|' || reviewed || '|' || pack_default, ',')
			from pack_attribute_classification where org_id = 'org'`, `71111111-1111-4111-8111-111111111111|magento|catalog|product|cost|1|financial|Margin|false|false`},
		{`select string_agg(id::text || '|' || pack_id || '|' || name || '|' || instruction || '|' || domain || '|' || action_kind || '|' || compiled_policy::text || '|' || daily_cap || '|' || cooldown_seconds || '|' || enabled || '|' || suspended_reason, ',')
			from pack_auto_rule where org_id = 'org'`, `72222222-2222-4222-8222-222222222222|magento|rename|Rename|catalog|magento.manage_catalog|{"a": 1}|3|60|false|daily_cap_exhausted`},
		{`select string_agg(id::text || '|' || pack_id || '|' || kind || '|' || entity_ref || '|' || status || '|' || draft::text || '|' || evidence::text, ',')
			from pack_handoff where org_id = 'org'`, `73333333-3333-4333-8333-333333333333|magento|online_refund|order:1|ready_for_human|{"amount": 10}|{"memo": "draft"}`},
		{`select ((select count(*) from magento_store_control) + (select count(*) from magento_attribute_classification)
			+ (select count(*) from magento_auto_rule) + (select count(*) from magento_financial_handoff))::text`, `4`},
	} {
		if got := rowText(t, db, c.query); got != c.want {
			t.Errorf("%s\n got %s\nwant %s", c.query, got, c.want)
		}
	}
}
