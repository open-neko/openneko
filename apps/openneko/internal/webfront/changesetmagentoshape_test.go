package webfront

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/open-neko/neko/apps/openneko/internal/packs"
	"github.com/open-neko/neko/apps/openneko/internal/secrets"
)

func magentoShapeProduct() map[string]any {
	return map[string]any{
		"sku":   "MARINA-CRN2001",
		"name":  "Thaddeus Coffee Table",
		"price": 7700.0,
		"custom_attributes": []any{
			map[string]any{"attribute_code": "image", "value": "/M/A/MARINA-CRN2001.jpg"},
			map[string]any{"attribute_code": "tax_class_id", "value": "2"},
			map[string]any{"attribute_code": "special_price", "value": "7200.000000"},
			map[string]any{"attribute_code": "cost", "value": "5000"},
		},
		"tier_prices": []any{map[string]any{"customer_group_id": 0.0, "qty": 5.0, "value": 7400.0}},
	}
}

func magentoShapeRig(t *testing.T, product map[string]any, earlierToday float64, noClear bool) (*API, func(kind, payload string) (string, error), func(q string, args ...any) string, func(id string)) {
	t.Helper()
	return magentoShopRig(t, &fakeMagento{products: map[string]map[string]any{"MARINA-CRN2001": product}}, earlierToday, noClear)
}

func magentoShopRig(t *testing.T, shop *fakeMagento, earlierToday float64, noClear bool) (*API, func(kind, payload string) (string, error), func(q string, args ...any) string, func(id string)) {
	t.Helper()
	f, create, text, approve := magentoShopFront(t, shop, earlierToday, noClear)
	return f.API, create, text, approve
}

func magentoShopFront(t *testing.T, shop *fakeMagento, earlierToday float64, noClear bool) (*Front, func(kind, payload string) (string, error), func(q string, args ...any) string, func(id string)) {
	t.Helper()
	packsDir, err := filepath.Abs(filepath.Join("..", "..", "..", "..", "packs"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENNEKO_PACKS_DIR", packsDir)
	f, db := memoryFront(t)
	a := f.API
	srv := httptest.NewServer(shop)
	t.Cleanup(srv.Close)
	graphqlURL := srv.URL + "/api/v1/graphql"
	const sourceID = "52222222-2222-4222-8222-222222222224"
	seed(t, db, `insert into data_source (id, org_id, kind, name, graphql_url, mcp_url, auth_mode, is_default, enabled)
		values ($1, 'org', 'graphjin', 'magento', $2, $3, 'jwt', true, true)`, sourceID, graphqlURL, srv.URL+"/api/v1/mcp")
	cfg, _ := json.Marshal(map[string]any{"magento.base_url": srv.URL + "/", "magento.store_code": "default", "magento.base_currency": "AED",
		"_runtime": map[string]any{"source": map[string]any{"id": sourceID, "graphqlUrl": graphqlURL, "authMode": "jwt"}}})
	const installID = "51111111-1111-4111-8111-111111111113"
	seed(t, db, `insert into pack_install (id, org_id, pack_id, version, status, manifest_hash, config, installed_at)
		values ($2, 'org', 'magento', '2.0.0', 'installed', 'h', $1::jsonb, now())`, string(cfg), installID)
	if err := secrets.Write(secrets.Store{"pack.magento": {"MAGENTO_INTEGRATION_TOKEN": "magento-secret-token"}}, a.SecretsDir); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"magento.manage_catalog", "magento.undo_changeset"} {
		action := magentoPackAction(t, kind)
		if noClear {
			operations, _ := action["adapter"].(map[string]any)["operations"].(map[string]any)
			for _, op := range operations {
				units, _ := op.(map[string]any)["units"].(map[string]any)
				if value, ok := units["value"].(map[string]any); ok {
					delete(value["in"].([]any)[0].(map[string]any), "clear")
				}
			}
		}
		def, _ := json.Marshal(action)
		seed(t, db, `insert into pack_action_definition (org_id, kind, description, definition, definition_hash, readiness, enabled)
			values ('org', $1, $1, $2::jsonb, 'h', 'ready', true)`, kind, string(def))
		seed(t, db, `insert into pack_artifact (pack_install_id, org_id, artifact_kind, artifact_key, target_ref, desired_hash, last_applied_hash, ownership, readiness)
			values ($1, 'org', 'action', $2, $2, 'h', 'h', 'managed', 'ready')`, installID, kind)
	}
	seed(t, db, `insert into pack_domain_control (org_id, pack_id, domain, risk_class, enabled, auto_execute, caps) values ('org', 'magento', 'catalog', 2, true, false, '{}')`)
	if earlierToday > 0 {
		seed(t, db, `insert into action_changeset (org_id, domain, operation_id, risk_class, status, idempotency_key, projected_exposure, pack_id, projected_currency, created_at)
			values ('org', 'catalog', 'product_update', 2, 'applied', 'earlier-change', $1, 'magento', 'AED', now() - interval '2 hours')`, earlierToday)
	}
	create := func(kind, payload string) (string, error) {
		in, _ := jsParse([]byte(`{"orgId":"org","scope":"external","kind":"` + kind + `","status":"pending_approval","summary":"Price","actorUserId":"member","actorRole":"member","actorBackend":"ax","payload":` + payload + `}`))
		out, err := a.createActionRequestInGo(context.Background(), in.(*jsObj))
		if err != nil {
			return "", err
		}
		return out.vals["id"].(string), nil
	}
	text := func(q string, args ...any) string { t.Helper(); return rowText(t, db, q, args...) }
	approve := func(id string) {
		seed(t, db, `update action_request set status = 'approved', approved_by_user_id = 'admin', approved_at = now() where id = $1::uuid`, id)
	}
	return f, create, text, approve
}

func TestMagentoProductPriceChangeCountsOnlyTheDifference(t *testing.T) {
	a, create, text, approve := magentoShapeRig(t, magentoShapeProduct(), 14400, false)
	ctx := context.Background()
	reqID, err := create("magento.manage_catalog", `{"operation":"product_update","scope":{"store":"default"},"idempotency_key":"price-marina-1","rows":[{"entity_ref":"MARINA-CRN2001","path":{"sku":"MARINA-CRN2001"},"body":{"product":{"sku":"MARINA-CRN2001","price":7500,"custom_attributes":[{"attribute_code":"special_price","value":"7000"}],"tier_prices":[{"customer_group_id":0,"qty":5,"value":7300}]}}}]}`)
	if err != nil {
		t.Fatalf("a price change of 200, a special price change of 200 and a tier price change of 100: %v", err)
	}
	changeset := text(`select payload->>'changeset_id' from action_request where id = $1::uuid`, reqID)
	if got := text(`select projected_exposure::float8::text || '|' || projected_currency from action_changeset where id = $1::uuid`, changeset); got != "500|AED" {
		t.Fatalf("recorded change: %s, want 500|AED", got)
	}
	if got := text(`select (payload->'preview'->'escalations')::text from action_request where id = $1::uuid`, reqID); got != "[]" {
		t.Fatalf("price changes under the delta limit escalated: %s", got)
	}
	if got := text(`select payload->'preview'->>'projected_exposure' from action_request where id = $1::uuid`, reqID); got != "500" {
		t.Fatalf("preview exposure: %s", got)
	}
	approve(reqID)
	if err := a.ActionExecute(ctx, "org", reqID); err != nil {
		t.Fatalf("run-time check: %v", err)
	}
	if got := text(`select status from action_changeset where id = $1::uuid`, changeset); got != "applied" {
		t.Fatalf("change status: %s", got)
	}
	if _, err := create("magento.manage_catalog", `{"operation":"product_update","scope":{"store":"default"},"idempotency_key":"price-marina-2","rows":[{"entity_ref":"MARINA-CRN2001","path":{"sku":"MARINA-CRN2001"},"body":{"product":{"sku":"MARINA-CRN2001","price":7400}}}]}`); err != nil {
		t.Fatalf("a change of 100 that brings the day to the limit: %v", err)
	}
	undoID, err := create("magento.undo_changeset", `{"changeset_id":"`+changeset+`","idempotency_key":"undo-price-marina-1"}`)
	if err != nil {
		t.Fatalf("undo: %v", err)
	}
	inverse := text(`select payload->>'changeset_id' from action_request where id = $1::uuid`, undoID)
	if got := text(`select (r.after_image->'product'->>'price') || '|' || (r.after_image->'product'->'tier_prices'->0->>'value') || '|' ||
		(select x->>'value' from jsonb_array_elements(r.after_image->'product'->'custom_attributes') x where x->>'attribute_code' = 'special_price') || '|' || coalesce(c.projected_exposure::text, 'none')
		from action_changeset c join action_changeset_row r on r.changeset_id = c.id where c.id = $1::uuid`, inverse); got != "7700|7400|7200.000000|none" {
		t.Fatalf("undo draft: %s", got)
	}
	if got := text(`select jsonb_array_length(r.after_image->'product'->'custom_attributes') from action_changeset_row r where r.changeset_id = $1::uuid`, inverse); got != "1" {
		t.Fatalf("the undo sends %s store attributes, want only the special price", got)
	}
	approve(undoID)
	if err := a.ActionExecute(ctx, "org", undoID); err != nil {
		t.Fatalf("undo: %v", err)
	}
	if got := text(`select status from action_changeset where id = $1::uuid`, inverse); got != "applied" {
		t.Fatalf("undo status: %s", got)
	}
}

func magentoShapeNewItemProduct() map[string]any {
	return map[string]any{
		"sku":   "MARINA-CRN2001",
		"price": 100.0,
		"custom_attributes": []any{
			map[string]any{"attribute_code": "image", "value": "/M/A/MARINA-CRN2001.jpg"},
			map[string]any{"attribute_code": "tax_class_id", "value": "2"},
		},
	}
}

const magentoNewSpecialPrice = `{"operation":"product_update","scope":{"store":"default"},"idempotency_key":"special-marina-1","rows":[{"entity_ref":"MARINA-CRN2001","path":{"sku":"MARINA-CRN2001"},"body":{"product":{"sku":"MARINA-CRN2001","custom_attributes":[{"attribute_code":"special_price","value":"90"}]}}}]}`

func magentoShapeCard(t *testing.T, a *API, text func(q string, args ...any) string, id string) []string {
	t.Helper()
	payload, err := jsParse([]byte(text(`select payload::text from action_request where id = $1::uuid`, id)))
	if err != nil {
		t.Fatal(err)
	}
	return a.approvalFactsFor(context.Background(), "org", text(`select kind from action_request where id = $1::uuid`, id), payload).Lines
}

func TestUndoRemovesAStoreAttributeThatTheChangeAdded(t *testing.T) {
	product := magentoShapeNewItemProduct()
	a, create, text, approve := magentoShapeRig(t, product, 0, false)
	ctx := context.Background()
	reqID, err := create("magento.manage_catalog", magentoNewSpecialPrice)
	if err != nil {
		t.Fatal(err)
	}
	if got := magentoShapeCard(t, a, text, reqID); !slices.Equal(got, []string{"Change the special price of MARINA-CRN2001 from no special price to AED\u00a090.00."}) {
		t.Fatalf("change card: %q", got)
	}
	approve(reqID)
	if err := a.ActionExecute(ctx, "org", reqID); err != nil {
		t.Fatal(err)
	}
	changeset := text(`select payload->>'changeset_id' from action_request where id = $1::uuid`, reqID)
	if got := text(`select status from action_changeset where id = $1::uuid`, changeset); got != "applied" {
		t.Fatalf("change status: %s", got)
	}
	undoID, err := create("magento.undo_changeset", `{"changeset_id":"`+changeset+`","idempotency_key":"undo-special-marina-1"}`)
	if err != nil {
		t.Fatalf("undo: %v", err)
	}
	inverse := text(`select payload->>'changeset_id' from action_request where id = $1::uuid`, undoID)
	if got := text(`select (r.after_image->'product'->'custom_attributes')::text from action_changeset_row r where r.changeset_id = $1::uuid`, inverse); got != `[{"value": null, "attribute_code": "special_price"}]` {
		t.Fatalf("undo body: %s", got)
	}
	if got := magentoShapeCard(t, a, text, undoID); !slices.Equal(got, []string{"Remove the special price of MARINA-CRN2001."}) {
		t.Fatalf("undo card: %q", got)
	}
	approve(undoID)
	if err := a.ActionExecute(ctx, "org", undoID); err != nil {
		t.Fatalf("undo run: %v", err)
	}
	if got := text(`select status from action_changeset where id = $1::uuid`, inverse); got != "applied" {
		t.Fatalf("undo status: %s", got)
	}
	for _, item := range product["custom_attributes"].([]any) {
		if item.(map[string]any)["attribute_code"] == "special_price" {
			t.Fatalf("the store keeps the special price: %v", product)
		}
	}
}

func TestNoUndoClaimsToRemoveAnAttributeItCannotClear(t *testing.T) {
	a, create, text, approve := magentoShapeRig(t, magentoShapeNewItemProduct(), 0, true)
	ctx := context.Background()
	reqID, err := create("magento.manage_catalog", magentoNewSpecialPrice)
	if err != nil {
		t.Fatal(err)
	}
	if got := magentoShapeCard(t, a, text, reqID); !slices.Contains(got, "OpenNeko cannot undo the new special price of MARINA-CRN2001. A person must remove it.") {
		t.Fatalf("change card: %q", got)
	}
	approve(reqID)
	if err := a.ActionExecute(ctx, "org", reqID); err != nil {
		t.Fatal(err)
	}
	changeset := text(`select payload->>'changeset_id' from action_request where id = $1::uuid`, reqID)
	_, err = create("magento.undo_changeset", `{"changeset_id":"`+changeset+`","idempotency_key":"undo-special-marina-2"}`)
	if err == nil || !strings.Contains(err.Error(), "OpenNeko cannot remove the special price of MARINA-CRN2001 by itself, so it made no undo. A person must remove it in Magento Admin.") {
		t.Fatalf("undo: %v", err)
	}
	if got := text(`select count(*) from action_changeset where inverse_of_id = $1::uuid`, changeset); got != "0" {
		t.Fatalf("undo change sets: %s", got)
	}
	if got := text(`select kind || '|' || entity_ref || '|' || status || '|' || (draft->'remove')::text from pack_handoff where org_id = 'org'`); got != `undo|MARINA-CRN2001|ready_for_human|["special price"]` {
		t.Fatalf("handoff: %s", got)
	}
}

func TestMagentoPriceChangeOverTheCeilingCountsTheDifference(t *testing.T) {
	_, create, text, _ := magentoShapeRig(t, magentoShapeProduct(), 0, false)
	_, err := create("magento.manage_catalog", `{"operation":"product_update","scope":{"store":"default"},"idempotency_key":"price-marina-big","rows":[{"entity_ref":"MARINA-CRN2001","path":{"sku":"MARINA-CRN2001"},"body":{"product":{"sku":"MARINA-CRN2001","price":1600}}}]}`)
	want := "This change moves " + changeMoney(6100, "AED") + ". One change may move " + changeMoney(5000, "AED") + " at most. Make a smaller change, or ask an administrator to raise the limit in the pack settings."
	if err == nil || err.Error() != want+" Refused change: Change the price of MARINA-CRN2001 from "+changeMoney(7700, "AED")+" to "+changeMoney(1600, "AED")+"." {
		t.Fatalf("a price change of 6,100: %v", err)
	}
	if got := text(`select failure_reason from action_request where org_id = 'org'`); got != want {
		t.Fatalf("stored reason: %s", got)
	}
}

func TestARefusedChangeNamesTheRecordAndItemsInBusinessWords(t *testing.T) {
	product := magentoShapeNoSpecialPrice()
	product["custom_attributes"] = append(product["custom_attributes"].([]any),
		map[string]any{"attribute_code": "special_price", "value": "700.000000"},
		map[string]any{"attribute_code": "special_from_date", "value": "2026-12-01 00:00:00"})
	a, create, text, _ := magentoShapeRig(t, product, 0, false)
	_, err := create("magento.manage_catalog", `{"operation":"product_update","scope":{"store":"default"},"idempotency_key":"clear-special-marina","rows":[{"entity_ref":"MARINA-CRN2001","path":{"sku":"MARINA-CRN2001"},"body":{"product":{"sku":"MARINA-CRN2001","custom_attributes":[{"attribute_code":"special_price","value":""},{"attribute_code":"special_from_date","value":""}]}}}]}`)
	sentence := "This change moves " + changeMoney(7000, "AED") + ". One change may move " + changeMoney(5000, "AED") + " at most. Make a smaller change, or ask an administrator to raise the limit in the pack settings."
	if err == nil || !strings.HasPrefix(err.Error(), sentence+" Refused change: ") {
		t.Fatalf("refusal: %v", err)
	}
	for _, raw := range []string{"special_price", "special_from_date", "attribute_code", "entity_ref", "product_update", "clear-special-marina", "idempotency"} {
		if strings.Contains(err.Error(), raw) {
			t.Fatalf("the refusal carries %q: %v", raw, err)
		}
	}
	if !strings.Contains(err.Error(), "special price") || !strings.Contains(err.Error(), "MARINA-CRN2001") {
		t.Fatalf("the refusal names no record or item: %v", err)
	}
	if got := text(`select failure_reason from action_request where org_id = 'org'`); got != sentence {
		t.Fatalf("stored reason: %s", got)
	}
	lines := magentoShapeCard(t, a, text, text(`select id::text from action_request where org_id = 'org'`))
	if len(lines) == 0 || !strings.HasSuffix(err.Error(), strings.Join(lines, " ")) {
		t.Fatalf("task details: %q", lines)
	}
	for _, line := range lines {
		if strings.Contains(line, "_") || strings.Contains(line, ": ") {
			t.Fatalf("task detail in raw words: %q", line)
		}
	}
}

func TestMagentoChangeOverTheDailyLimitSaysWhatToDo(t *testing.T) {
	_, create, text, _ := magentoShapeRig(t, magentoShapeProduct(), 14800, false)
	_, err := create("magento.manage_catalog", `{"operation":"product_update","scope":{"store":"default"},"idempotency_key":"price-marina-day","rows":[{"entity_ref":"MARINA-CRN2001","path":{"sku":"MARINA-CRN2001"},"body":{"product":{"sku":"MARINA-CRN2001","price":7400}}}]}`)
	want := "This change moves " + changeMoney(300, "AED") + ". With the changes of the last 24 hours in this area, the total is " + changeMoney(15100, "AED") +
		". The changes of one day may move " + changeMoney(15000, "AED") + " at most. Try again later, make a smaller change, or ask an administrator to raise the limit in the pack settings."
	if err == nil || err.Error() != want+" Refused change: Change the price of MARINA-CRN2001 from "+changeMoney(7700, "AED")+" to "+changeMoney(7400, "AED")+"." {
		t.Fatalf("a change over the daily limit: %v", err)
	}
	if got := text(`select failure_reason from action_request where org_id = 'org'`); got != want {
		t.Fatalf("stored reason: %s", got)
	}
}

func magentoShapeNoSpecialPrice() map[string]any {
	return map[string]any{
		"sku":   "MARINA-CRN2001",
		"price": 7700.0,
		"custom_attributes": []any{
			map[string]any{"attribute_code": "image", "value": "/M/A/MARINA-CRN2001.jpg"},
			map[string]any{"attribute_code": "tax_class_id", "value": "2"},
		},
	}
}

func magentoSpecialPrice(key, value string) string {
	return `{"operation":"product_update","scope":{"store":"default"},"idempotency_key":"` + key + `","rows":[{"entity_ref":"MARINA-CRN2001","path":{"sku":"MARINA-CRN2001"},"body":{"product":{"sku":"MARINA-CRN2001","custom_attributes":[{"attribute_code":"special_price","value":"` + value + `"}]}}}]}`
}

func TestNewSpecialPriceCountsTheMoveFromThePrice(t *testing.T) {
	a, create, text, approve := magentoShapeRig(t, magentoShapeNoSpecialPrice(), 0, false)
	ctx := context.Background()
	reqID, err := create("magento.manage_catalog", magentoSpecialPrice("special-7000", "7000"))
	if err != nil {
		t.Fatalf("a new special price of 7,000 on a price of 7,700: %v", err)
	}
	changeset := text(`select payload->>'changeset_id' from action_request where id = $1::uuid`, reqID)
	if got := text(`select projected_exposure::float8::text from action_changeset where id = $1::uuid`, changeset); got != "700" {
		t.Fatalf("recorded change: %s, want 700", got)
	}
	if got := text(`select payload->'preview'->>'projected_exposure' || '|' || (payload->'preview'->'escalations')::text from action_request where id = $1::uuid`, reqID); got != "700|[]" {
		t.Fatalf("preview: %s", got)
	}
	if got := magentoShapeCard(t, a, text, reqID); !slices.Equal(got, []string{"Change the special price of MARINA-CRN2001 from no special price to AED\u00a07,000.00."}) {
		t.Fatalf("change card: %q", got)
	}
	approve(reqID)
	if err := a.ActionExecute(ctx, "org", reqID); err != nil {
		t.Fatalf("run-time check: %v", err)
	}
	undoID, err := create("magento.undo_changeset", `{"changeset_id":"`+changeset+`","idempotency_key":"undo-special-7000"}`)
	if err != nil {
		t.Fatalf("undo: %v", err)
	}
	inverse := text(`select payload->>'changeset_id' from action_request where id = $1::uuid`, undoID)
	if got := text(`select coalesce(projected_exposure::text, 'none') from action_changeset where id = $1::uuid`, inverse); got != "none" {
		t.Fatalf("the undo counts %s", got)
	}
	if got := text(`select sum(projected_exposure)::float8::text from action_changeset where org_id = 'org'`); got != "700" {
		t.Fatalf("day sum: %s", got)
	}
}

func TestNewSpecialPriceFarBelowThePriceNeedsAPerson(t *testing.T) {
	_, create, text, _ := magentoShapeRig(t, magentoShapeNoSpecialPrice(), 0, false)
	reqID, err := create("magento.manage_catalog", magentoSpecialPrice("special-6000", "6000"))
	if err != nil {
		t.Fatal(err)
	}
	if got := text(`select payload->'preview'->>'projected_exposure' || '|' || (payload->'preview'->'escalations')::text from action_request where id = $1::uuid`, reqID); got != `1700|["This change moves a price by 22.08%. A change that runs by itself may move a price by 10% at most, so an administrator must approve it."]` {
		t.Fatalf("preview: %s", got)
	}
}

func TestKeyedItemWithoutBaselineCountsItsWholeValue(t *testing.T) {
	op := &changesetOperation{Units: map[string]changesetUnit{"value": {Unit: "money", In: []changesetMoneyList{
		{List: "custom_attributes", Key: "attribute_code", Codes: []string{"special_price", "cost"}, Baselines: map[string]string{"special_price": "price"}},
	}}}}
	before, _ := jsParse([]byte(`{"sku":"MB01","price":"34.00","custom_attributes":[{"attribute_code":"image","value":"x"}]}`))
	after, _ := jsParse([]byte(`{"sku":"MB01","custom_attributes":[{"attribute_code":"special_price","value":"30"},{"attribute_code":"cost","value":"12"}]}`))
	rows := []packs.ChangeRow{{BeforeImage: changesetKeyedLists(op).baseline(before, after), AfterImage: after}}
	if got, err := changesetExposure(op, rows); err != nil || got != 16 {
		t.Fatalf("moved %v %v, want 16: special price from 34 to 30 and a new cost of 12", got, err)
	}
	if got := jsStringify(before, false); strings.Contains(got, "special_price") {
		t.Fatalf("the stored record changed: %s", got)
	}
}

func TestMovingTheEndDateOfAStoredSpecialPriceCountsTheMoveFromThePrice(t *testing.T) {
	product := magentoShapeNoSpecialPrice()
	product["custom_attributes"] = append(product["custom_attributes"].([]any),
		map[string]any{"attribute_code": "special_price", "value": "1.000000"},
		map[string]any{"attribute_code": "special_to_date", "value": "2026-01-01 00:00:00"})
	_, createLarge, _, _ := magentoShapeRig(t, product, 0, false)
	_, err := createLarge("magento.manage_catalog", `{"operation":"product_update","scope":{"store":"default"},"idempotency_key":"special-end","rows":[{"entity_ref":"MARINA-CRN2001","path":{"sku":"MARINA-CRN2001"},"body":{"product":{"sku":"MARINA-CRN2001","custom_attributes":[{"attribute_code":"special_to_date","value":"2027-12-31 00:00:00"}]}}}]}`)
	if want := "This change moves " + changeMoney(7699, "AED") + ". One change may move " + changeMoney(5000, "AED") + " at most."; err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Fatalf("a new end date for a stored special price of 1 on a price of 7,700: %v", err)
	}
	product["price"] = 100.0
	_, create, text, _ := magentoShapeRig(t, product, 0, false)
	reqID, err := create("magento.manage_catalog", `{"operation":"product_update","scope":{"store":"default"},"idempotency_key":"special-end-small","rows":[{"entity_ref":"MARINA-CRN2001","path":{"sku":"MARINA-CRN2001"},"body":{"product":{"sku":"MARINA-CRN2001","custom_attributes":[{"attribute_code":"special_to_date","value":null}]}}}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if got := text(`select payload->'preview'->>'projected_exposure' || '|' || (payload->'preview'->'escalations')::text from action_request where id = $1::uuid`, reqID); got != `99|["This change moves a price by 99.00%. A change that runs by itself may move a price by 10% at most, so an administrator must approve it."]` {
		t.Fatalf("preview of a cleared end date: %s", got)
	}
}

func TestCompanionChangeWithoutAStoredMoneyItemCountsNothing(t *testing.T) {
	op := &changesetOperation{Units: map[string]changesetUnit{"value": {Unit: "money", In: []changesetMoneyList{
		{List: "custom_attributes", Key: "attribute_code", Codes: []string{"special_price"}, Baselines: map[string]string{"special_price": "price"},
			With: map[string][]string{"special_price": {"special_from_date", "special_to_date"}}},
	}}}}
	before, _ := jsParse([]byte(`{"sku":"MB01","price":"34.00","custom_attributes":[{"attribute_code":"special_to_date","value":"2026-01-01"}]}`))
	after, _ := jsParse([]byte(`{"sku":"MB01","custom_attributes":[{"attribute_code":"special_to_date","value":null}]}`))
	if got, err := changesetExposure(op, []packs.ChangeRow{changesetCapRow(op, asJSObj(before), after)}); err != nil || got != 0 {
		t.Fatalf("moved %v %v, want 0", got, err)
	}
	stored, _ := jsParse([]byte(`{"sku":"MB01","price":"34.00","custom_attributes":[{"attribute_code":"special_price","value":"30"}]}`))
	if got, err := changesetExposure(op, []packs.ChangeRow{changesetCapRow(op, asJSObj(stored), after)}); err != nil || got != 4 {
		t.Fatalf("moved %v %v, want 4", got, err)
	}
	if got := jsStringify(after, false); strings.Contains(got, "special_price") {
		t.Fatalf("the body changed: %s", got)
	}
}
