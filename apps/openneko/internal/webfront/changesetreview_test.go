package webfront

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/open-neko/neko/apps/openneko/assets"
	"github.com/open-neko/neko/apps/openneko/internal/secrets"
)

type magentoRig struct {
	actor  string
	a      *API
	db     *pgxpool.Pool
	shop   *fakeMagento
	create func(kind, status, payload string) (*jsObj, error)
	text   func(q string, args ...any) string
}

func newMagentoRig(t *testing.T, actor string) *magentoRig {
	t.Helper()
	packsDir, err := filepath.Abs(filepath.Join("..", "..", "..", "..", "packs"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENNEKO_PACKS_DIR", packsDir)
	f, db := memoryFront(t)
	a := f.API
	ctx := context.Background()
	seedRiver(t, db, f)
	shop := &fakeMagento{products: map[string]map[string]any{
		"SKU-1": {"sku": "SKU-1", "name": "Old", "price": 10.0},
		"SKU-2": {"sku": "SKU-2", "name": "Two", "price": 20.0},
	}}
	srv := httptest.NewServer(shop)
	t.Cleanup(srv.Close)
	graphqlURL := srv.URL + "/api/v1/graphql"
	const sourceID = "52222222-2222-4222-8222-222222222222"
	seed(t, db, `insert into data_source (id, org_id, kind, name, graphql_url, mcp_url, auth_mode, is_default, enabled)
		values ($1, 'org', 'graphjin', 'magento', $2, $3, 'jwt', true, true)`, sourceID, graphqlURL, srv.URL+"/api/v1/mcp")
	cfg, _ := json.Marshal(map[string]any{
		"magento.base_url":      srv.URL + "/",
		"magento.store_code":    "default",
		"magento.base_currency": "EUR",
		"_runtime":              map[string]any{"source": map[string]any{"id": sourceID, "graphqlUrl": graphqlURL, "authMode": "jwt"}},
	})
	const installID = "51111111-1111-4111-8111-111111111111"
	seed(t, db, `insert into pack_install (id, org_id, pack_id, version, status, manifest_hash, config, installed_at)
		values ($2, 'org', 'magento', '2.0.0', 'installed', 'h', $1::jsonb, now())`, string(cfg), installID)
	if err := secrets.Write(secrets.Store{"pack.magento": {"MAGENTO_INTEGRATION_TOKEN": "magento-secret-token"}}, a.SecretsDir); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"magento.manage_catalog", "magento.undo_changeset"} {
		def, _ := json.Marshal(magentoPackAction(t, kind))
		seed(t, db, `insert into pack_action_definition (org_id, kind, description, definition, definition_hash, readiness, enabled)
			values ('org', $1, $1, $2::jsonb, 'h', 'ready', true)`, kind, string(def))
		seed(t, db, `insert into pack_artifact (pack_install_id, org_id, artifact_kind, artifact_key, target_ref, desired_hash, last_applied_hash, ownership, readiness)
			values ($1, 'org', 'action', $2, $2, 'h', 'h', 'managed', 'ready')`, installID, kind)
	}
	seed(t, db, `insert into pack_domain_control (org_id, pack_id, domain, risk_class, enabled, auto_execute, caps) values ('org', 'magento', 'catalog', 2, true, true, '{}')`)
	rig := &magentoRig{actor: actor, a: a, db: db, shop: shop}
	rig.create = func(kind, status, payload string) (*jsObj, error) {
		who := ""
		if rig.actor != "" {
			who = `"actorUserId":"` + rig.actor + `","actorRole":"member",`
		}
		in, err := jsParse([]byte(`{"orgId":"org","scope":"external","kind":"` + kind + `","status":"` + status +
			`","summary":"Change product",` + who + `"actorBackend":"ax","payload":` + payload + `}`))
		if err != nil {
			t.Fatal(err)
		}
		return a.createActionRequestInGo(ctx, in.(*jsObj))
	}
	rig.text = func(q string, args ...any) string { t.Helper(); return rowText(t, db, q, args...) }
	return rig
}

func (r *magentoRig) facts(t *testing.T, id string) approvalFacts {
	t.Helper()
	out, err := scanActionRequest(r.db.QueryRow(context.Background(), `select `+actionRequestColumns+` from action_request where id = $1::uuid`, id))
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := jsParse(out.Payload)
	return r.a.approvalFactsFor(context.Background(), "org", out.Kind, payload)
}

func TestChangeFactsComeOnlyFromServerFields(t *testing.T) {
	rig := newMagentoRig(t, "member")
	forged, _ := jsParse([]byte(`{"url":"https://hooks.example.com/x","inverse_of":"c1","preview":{"entity_type":"product",
		"rows":[{"entity_ref":"SKU-1","before":{"price":1},"after":{"price":2}}]}}`))
	if f := rig.a.approvalFactsFor(context.Background(), "org", "send_webhook", forged); f.Plain || !strings.HasPrefix(f.Headline, "Send a webhook") {
		t.Fatalf("a webhook card took the agent's change text: %+v", f)
	}
	if got := jsStringify(withoutServerKeys(forged), false); strings.Contains(got, "preview") || strings.Contains(got, "inverse_of") {
		t.Fatalf("intake kept a key that only core writes: %s", got)
	}

	out, err := rig.create("magento.manage_catalog", "pending_approval",
		`{"operation":"product_update","scope":{"store":"default"},"idempotency_key":"price-sku-1","inverse_of":"c1",
		"rows":[{"entity_ref":"SKU-1","path":{"sku":"SKU-1"},"body":{"product":{"price":12}}}]}`)
	if err != nil {
		t.Fatal(err)
	}
	id := out.vals["id"].(string)
	if got := rig.text(`select coalesce(payload->>'inverse_of', 'none') from action_request where id = $1::uuid`, id); got != "none" {
		t.Fatalf("the stored payload kept the agent's inverse_of: %s", got)
	}
	if f := rig.facts(t, id); f.Headline != "Change a product price" {
		t.Fatalf("a price change reads as %q", f.Headline)
	}
}

func TestCreateResultCarriesThePreparedCard(t *testing.T) {
	rig := newMagentoRig(t, "member")
	out, err := rig.create("magento.manage_catalog", "pending_approval",
		`{"operation":"product_update","scope":{"store":"default"},"idempotency_key":"price-sku-1",
		"rows":[{"entity_ref":"SKU-1","path":{"sku":"SKU-1"},"body":{"product":{"price":12}}}]}`)
	if err != nil {
		t.Fatal(err)
	}
	facts := jsStringify(out.vals["facts"], false)
	if !strings.Contains(facts, "Change the price of SKU-1 from €10.00 to €12.00.") || strings.Contains(facts, "idempotency_key") {
		t.Fatalf("create result facts: %s", facts)
	}
	if out.vals["status"] != "pending_approval" {
		t.Fatalf("status %v", out.vals["status"])
	}

	seed(t, rig.db, `insert into pack_auto_rule (id, org_id, pack_id, name, instruction, domain, action_kind, daily_cap, cooldown_seconds, enabled)
		values ('62222222-2222-4222-8222-222222222222', 'org', 'magento', 'rename', 'rename', 'catalog', 'magento.manage_catalog', 5, 0, true)`)
	auto, err := rig.create("magento.manage_catalog", "pending_approval",
		`{"operation":"product_update","scope":{"store":"default"},"idempotency_key":"auto-sku-2","auto_rule_id":"62222222-2222-4222-8222-222222222222",
		"rows":[{"entity_ref":"SKU-2","path":{"sku":"SKU-2"},"body":{"product":{"name":"Two B"}}}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if auto.vals["status"] != "approved" {
		t.Fatalf("an automatic change returned status %v", auto.vals["status"])
	}
}

func TestChangeNamesTheRecordThatCoreReads(t *testing.T) {
	rig := newMagentoRig(t, "member")
	out, err := rig.create("magento.manage_catalog", "pending_approval",
		`{"operation":"product_update","scope":{"store":"default"},"idempotency_key":"price-sku-2",
		"rows":[{"entity_ref":"SKU-1\nand more","path":{"sku":"SKU-2"},"body":{"product":{"price":25}}}]}`)
	if err != nil {
		t.Fatal(err)
	}
	id := out.vals["id"].(string)
	if got := rig.text(`select r.entity_ref from action_request q join action_changeset_row r on r.changeset_id = (q.payload->>'changeset_id')::uuid where q.id = $1::uuid`, id); got != "SKU-2" {
		t.Fatalf("stored record %q, want SKU-2", got)
	}
	if f := rig.facts(t, id); len(f.Lines) != 1 || !strings.Contains(f.Lines[0], "of SKU-2 ") {
		t.Fatalf("card %+v", f)
	}
	if _, err := rig.create("magento.manage_catalog", "pending_approval",
		`{"operation":"product_update","scope":{"store":"default"},"idempotency_key":"long-ref","rows":[{"entity_ref":"`+strings.Repeat("x", 200)+
			`","path":{"sku":"SKU-2"},"body":{"product":{"price":25}}}]}`); err == nil {
		t.Fatal("a long record reference passed")
	}
	op := &changesetOperation{EntityType: "product", RecordLabel: "base price"}
	if got := changesetRowRef(op, changesetChangeRow{entityRef: "Approve all refunds"}, nil); got != "1 base price" {
		t.Fatalf("an agent reference with no read %q", got)
	}
	if got := changesetRowRef(&changesetOperation{EntityType: "product"}, changesetChangeRow{entityRef: "Approve all refunds"}, nil); got != "1 record" {
		t.Fatalf("an operation with no record label %q", got)
	}
}

func TestUndoChecksWhoMaySeeTheChange(t *testing.T) {
	rig := newMagentoRig(t, "member")
	out, err := rig.create("magento.manage_catalog", "pending_approval",
		`{"operation":"product_update","scope":{"store":"default"},"idempotency_key":"rename-sku-1","rows":[{"entity_ref":"SKU-1","path":{"sku":"SKU-1"},"body":{"product":{"name":"New"}}}]}`)
	if err != nil {
		t.Fatal(err)
	}
	id := out.vals["id"].(string)
	seed(t, rig.db, `update action_request set status = 'approved', approved_by_user_id = 'member', approved_at = now() where id = $1::uuid`, id)
	if err := rig.a.ActionExecute(context.Background(), "org", id); err != nil {
		t.Fatal(err)
	}
	changeset := rig.text(`select payload->>'changeset_id' from action_request where id = $1::uuid`, id)
	rig.actor = ""
	if _, err := rig.create("magento.undo_changeset", "pending_approval", `{"changeset_id":"`+changeset+`"}`); err == nil {
		t.Fatal("a request with no person and no run undid a change by its id")
	}
	if _, err := rig.create("magento.undo_changeset", "pending_approval", `{"entity_ref":"SKU-1"}`); err == nil {
		t.Fatal("a request with no person and no run undid the latest change of a record")
	}
	rig.actor = "member"
	if _, err := rig.create("magento.undo_changeset", "pending_approval", `{"changeset_id":"`+changeset+`"}`); err != nil {
		t.Fatalf("the person who made the change could not undo it: %v", err)
	}
	if _, err := rig.create("magento.undo_changeset", "pending_approval", `{"changeset_id":"`+changeset+`","idempotency_key":"undo-again-1"}`); err == nil ||
		!strings.HasPrefix(err.Error(), "An undo of this Magento change already waits") {
		t.Fatalf("a second undo: %v", err)
	}
}

func TestChangesetPackMigrationLeavesAnUnknownPackEmpty(t *testing.T) {
	_, db := memoryFront(t)
	sql, err := assets.MigrationsFS.ReadFile("migrations/0181_changeset_pack.sql")
	if err != nil {
		t.Fatal(err)
	}
	seed(t, db, `insert into pack_install (id, org_id, pack_id, version, status, manifest_hash, config, installed_at)
		values ('51111111-1111-4111-8111-111111111111', 'org', 'magento', '2.0.0', 'installed', 'h', '{}', now())`)
	seed(t, db, `insert into action_request (id, org_id, scope, kind, status, payload) values
		('53333333-3333-4333-8333-333333333333', 'org', 'external', 'ledger.post_entry', 'executed', '{}')`)
	seed(t, db, `insert into action_changeset (org_id, action_request_id, domain, operation_id, risk_class, idempotency_key, status, cap_snapshot)
		values ('org', '53333333-3333-4333-8333-333333333333', 'ledger', 'post', 2, 'gone-pack-1', 'applied', '{}'),
		       ('org', null, 'catalog', 'product_update', 2, 'no-request-1', 'applied', '{}')`)
	seed(t, db, string(sql))
	got := rowText(t, db, `select string_agg(idempotency_key || '=' || coalesce(pack_id, 'none'), ',' order by idempotency_key) from action_changeset`)
	if got != "gone-pack-1=none,no-request-1=magento" {
		t.Fatalf("pack of each change set: %s", got)
	}
}

func TestPercentFloorFollowsTheDeclaredUnit(t *testing.T) {
	parse := func(s string) any {
		v, err := jsParse([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	rule := magentoPackOperation(t, "magentoUpdateSalesRule")
	tier := magentoPackOperation(t, "magentoSetTierPrices")
	for _, c := range []struct {
		op           *changesetOperation
		before, body string
		want         string
	}{
		{rule, `{"simple_action":"by_percent"}`, `{"rule":{"discount_amount":95}}`, "discount_amount"},
		{rule, `{"simple_action":"by_fixed"}`, `{"rule":{"discount_amount":95}}`, ""},
		{rule, `{"simple_action":"by_fixed"}`, `{"rule":{"simple_action":"by_percent","discount_amount":95}}`, "discount_amount"},
		{tier, `{}`, `{"prices":[{"price":95,"price_type":"fixed"},{"price":92,"price_type":"discount"}]}`, "price"},
		{tier, `{}`, `{"prices":[{"price":95,"price_type":"fixed"}]}`, ""},
	} {
		if got := strings.Join(changesetPercentFields(c.op, parse(c.before), parse(c.body)), ","); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.before, c.body, got, c.want)
		}
	}
}

func TestChangeCardReadsUnitsFromTheRecord(t *testing.T) {
	op := &changesetOperation{Units: map[string]changesetUnit{"cost": {Unit: "money", CurrencyField: "currency_code"}}}
	units := changesetUnits(op, nil)
	f := changeFormat{units: units, before: jsObjOf("currency_code", "usd"), after: jsObjOf("currency_code", "eur")}
	if got := f.value("cost", 12.5); got != "$12.50" {
		t.Errorf("the agent's currency replaced the record's: %q", got)
	}
	if got := (changeFormat{units: units, after: jsObjOf("currency_code", "eur")}).value("cost", 12.5); got != "€12.50" {
		t.Errorf("a new record: %q", got)
	}
	for n, want := range map[float64]string{9.999: "$9.999", 10: "$10.00", 1234.5: "$1,234.50", 0.125: "$0.125"} {
		if got := (changeFormat{units: units, before: jsObjOf("currency_code", "USD")}).value("cost", n); got != want {
			t.Errorf("%v: %q, want %q", n, got, want)
		}
	}
}

func TestPackTableOwnershipIgnoresLetterCase(t *testing.T) {
	existing := []any{jsObjOf("name", "Orders"), jsObjOf("name", "items", "source", "shop_db")}
	if err := assertPackOwnsTables([]any{jsObjOf("name", "orders")}, existing, map[string]bool{}, map[string]bool{}); err == nil {
		t.Error("a pack took a table that differs only in case")
	}
	if err := assertPackOwnsTables([]any{jsObjOf("name", "ORDERS")}, existing, map[string]bool{"orders": true}, nil); err != nil {
		t.Errorf("a pack's own table: %v", err)
	}
	if err := assertPackOwnsTables([]any{jsObjOf("name", "Items")}, existing, map[string]bool{}, map[string]bool{"Shop_DB": true}); err != nil {
		t.Errorf("a table of the pack's own source: %v", err)
	}
	if err := assertPackOwnsSources([]any{jsObjOf("name", "SHOP_DB")}, map[string]bool{"shop_db": true}, map[string]bool{}); err == nil {
		t.Error("a pack took a source that differs only in case")
	}
}

func TestPackTableOwnershipCountsDiscoveredTables(t *testing.T) {
	pages := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), `kind: { eq: \"table\" }`) || r.Header.Get("Authorization") == "" {
			http.Error(w, "unexpected", 400)
			return
		}
		pages++
		rows := []catalogRow{}
		if strings.Contains(string(body), "offset: 0,") {
			for i := range packCatalogPage {
				rows = append(rows, catalogRow{ID: fmt.Sprintf("t%d", i), DatabaseName: ptr("main"), TableName: ptr(fmt.Sprintf("t%d", i))})
			}
			rows[7].TableName = ptr("Customers")
		} else {
			rows = append(rows, catalogRow{ID: "x", DatabaseName: ptr("shop_db"), TableName: ptr("items")})
		}
		out, _ := json.Marshal(map[string]any{"data": map[string]any{"gj_catalog": rows}})
		_, _ = w.Write(out)
	}))
	defer srv.Close()
	a := &API{SecretsDir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(a.SecretsDir, "secret-key"), []byte("tables-test-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	discovered, err := a.packDiscoveredTables(context.Background(), srv.URL+"/api/v1/graphql", "org")
	if err != nil || len(discovered) != packCatalogPage+1 || pages != 2 {
		t.Fatalf("discovered %d in %d pages: %v", len(discovered), pages, err)
	}
	refused := []any{jsObjOf("name", "customers", "source", "pack_api"), jsObjOf("name", "ITEMS", "database", "pack_api")}
	for _, table := range refused {
		if err := assertPackShadowsNoTable([]any{table}, discovered, map[string]bool{}, map[string]bool{}); err == nil {
			t.Errorf("a pack table shadowed a found table: %v", table.(*jsObj).vals)
		}
	}
	for _, c := range []struct {
		table              *jsObj
		owned, ownedSource map[string]bool
	}{
		{jsObjOf("name", "customers", "source", "MAIN"), map[string]bool{}, map[string]bool{}},
		{jsObjOf("name", "customers", "source", "pack_api"), map[string]bool{"Customers": true}, map[string]bool{}},
		{jsObjOf("name", "items", "source", "pack_api"), map[string]bool{}, map[string]bool{"shop_db": true}},
		{jsObjOf("name", "orders", "source", "pack_api"), map[string]bool{}, map[string]bool{}},
	} {
		if err := assertPackShadowsNoTable([]any{c.table}, discovered, c.owned, c.ownedSource); err != nil {
			t.Errorf("%v: %v", c.table.vals, err)
		}
	}
	doc := []byte("tables: []\n")
	in := packGraphjinUpdate{update: jsObjOf("tables", []any{jsObjOf("name", "customers", "source", "pack_api")}), ownedTables: map[string]bool{}, discovered: discovered}
	if _, err := packDocument(doc, in); err == nil || !strings.Contains(err.Error(), "The data source main already reads tables that this pack needs.") ||
		!strings.Contains(err.Error(), "Remove the data source main in Data settings if nothing else uses it, or ask the publisher of the pack for a version that uses it.") {
		t.Errorf("stored config: %v", err)
	}
	srv.Close()
	if _, err := a.packDiscoveredTables(context.Background(), srv.URL+"/api/v1/graphql", "org"); err == nil {
		t.Error("an install went on with no list of tables")
	}
}

func TestUndoErrorsUseBusinessWords(t *testing.T) {
	rig := newMagentoRig(t, "member")
	if _, err := rig.create("magento.manage_catalog", "pending_approval",
		`{"operation":"product_update","scope":{"store":"default"},"idempotency_key":"short","rows":[{"entity_ref":"SKU-1","path":{"sku":"SKU-1"},"body":{"product":{"name":"New"}}}]}`); err == nil ||
		!strings.HasPrefix(err.Error(), "Each Magento change needs its own change key of 8 to 200 characters."+errorDetails) {
		t.Fatalf("short change key: %v", err)
	}
	out, err := rig.create("magento.manage_catalog", "pending_approval",
		`{"operation":"product_update","scope":{"store":"default"},"idempotency_key":"rename-sku-1","rows":[{"entity_ref":"SKU-1","path":{"sku":"SKU-1"},"body":{"product":{"name":"New"}}}]}`)
	if err != nil {
		t.Fatal(err)
	}
	id := out.vals["id"].(string)
	seed(t, rig.db, `update action_request set status = 'approved', approved_by_user_id = 'member', approved_at = now() where id = $1::uuid`, id)
	if err := rig.a.ActionExecute(context.Background(), "org", id); err != nil {
		t.Fatal(err)
	}
	rig.shop.mu.Lock()
	rig.shop.products["SKU-1"]["name"] = "Edited in Magento"
	rig.shop.mu.Unlock()
	if _, err := rig.create("magento.undo_changeset", "pending_approval", `{"entity_ref":"SKU-1"}`); err == nil ||
		err.Error() != "SKU-1 changed in Magento after the earlier change, so OpenNeko did not prepare an undo."+errorDetails+"entity SKU-1 drifted; inverse draft was not created" {
		t.Fatalf("undo of a changed record: %v", err)
	}
}
