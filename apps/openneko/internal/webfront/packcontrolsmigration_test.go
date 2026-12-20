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

func TestChangesetPackMigrationNamesThePack(t *testing.T) {
	_, db := memoryFront(t)
	ctx := t.Context()
	seed(t, db, `insert into organization (id, name) values ('plain', 'Plain') on conflict do nothing`)
	seed(t, db, `insert into pack_install (id, org_id, pack_id, version, status, manifest_hash, config) values
		('81111111-1111-4111-8111-111111111111', 'org', 'magento', '0.3.1', 'installed', 'h', '{}'),
		('82222222-2222-4222-8222-222222222222', 'org', 'ledger', '1.0.0', 'installed', 'h', '{}')`)
	seed(t, db, `insert into pack_artifact (pack_install_id, org_id, artifact_kind, artifact_key, target_ref, desired_hash, last_applied_hash, ownership, readiness)
		values ('82222222-2222-4222-8222-222222222222', 'org', 'action', 'ledger.post', 'ledger.post', 'h', 'h', 'managed', 'ready')`)
	seed(t, db, `insert into action_request (id, org_id, scope, kind, status, payload)
		values ('83333333-3333-4333-8333-333333333333', 'org', 'external', 'ledger.post', 'executed', '{}')`)
	seed(t, db, `insert into action_changeset (org_id, action_request_id, domain, operation_id, risk_class, idempotency_key, status) values
		('org', '83333333-3333-4333-8333-333333333333', 'books', 'post', 2, 'key-ledger', 'applied'),
		('org', null, 'catalog', 'product_update', 2, 'key-old', 'applied'),
		('plain', null, 'catalog', 'product_update', 2, 'key-plain', 'applied')`)
	sql, err := os.ReadFile("../../assets/migrations/0181_changeset_pack.sql")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := db.Exec(ctx, string(sql)); err != nil {
			t.Fatal(err)
		}
	}
	if got := rowText(t, db, `select string_agg(idempotency_key || '=' || coalesce(pack_id, '-'), ',' order by idempotency_key) from action_changeset`); got !=
		"key-ledger=ledger,key-old=magento,key-plain=-" {
		t.Errorf("pack ids: %s", got)
	}
}

func TestRejectedChangesetMigrationCancelsTheChange(t *testing.T) {
	_, db := memoryFront(t)
	ctx := t.Context()
	seed(t, db, `insert into action_request (id, org_id, scope, kind, status, payload) values
		('84444444-4444-4444-8444-444444444444', 'org', 'external', 'shop.manage_catalog', 'rejected', '{}'),
		('85555555-5555-4555-8555-555555555555', 'org', 'external', 'shop.manage_catalog', 'pending_approval', '{}')`)
	seed(t, db, `insert into action_changeset (org_id, action_request_id, domain, operation_id, risk_class, idempotency_key, status) values
		('org', '84444444-4444-4444-8444-444444444444', 'catalog', 'product_update', 2, 'key-rejected', 'pending_approval'),
		('org', '85555555-5555-4555-8555-555555555555', 'catalog', 'product_update', 2, 'key-waiting', 'pending_approval')`)
	sql, err := os.ReadFile("../../assets/migrations/0182_rejected_changeset_cancelled.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, string(sql)); err != nil {
		t.Fatal(err)
	}
	if got := rowText(t, db, `select string_agg(idempotency_key || '=' || status, ',' order by idempotency_key) from action_changeset`); got !=
		"key-rejected=cancelled,key-waiting=pending_approval" {
		t.Errorf("statuses: %s", got)
	}
}
