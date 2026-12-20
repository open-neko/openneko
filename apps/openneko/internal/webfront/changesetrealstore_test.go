package webfront

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func realStoreProduct() map[string]any {
	return map[string]any{
		"id":               2055.0,
		"sku":              "MARINA-CRN2001",
		"name":             "THADDEUS COFFEE TABLE",
		"price":            7700.0,
		"status":           1.0,
		"type_id":          "simple",
		"attribute_set_id": 4.0,
		"custom_attributes": []any{
			map[string]any{"attribute_code": "image", "value": "/M/A/MARINA-CRN2001.jpg"},
			map[string]any{"attribute_code": "url_key", "value": "thaddeus-coffee-table"},
			map[string]any{"attribute_code": "msrp_display_actual_price_type", "value": "0"},
			map[string]any{"attribute_code": "tax_class_id", "value": "0"},
			map[string]any{"attribute_code": "category_ids", "value": []any{"44"}},
			map[string]any{"attribute_code": "marina_finish", "value": "Polished"},
		},
		"extension_attributes": map[string]any{"website_ids": []any{1.0}, "stock_item": map[string]any{"qty": 8.0, "is_in_stock": true}},
		"tier_prices":          []any{},
	}
}

func realStoreMerge(stored, sent any) any {
	out, _ := stored.([]any)
	for _, s := range sent.([]any) {
		item := s.(map[string]any)
		code := item["attribute_code"]
		out = slices.DeleteFunc(out, func(o any) bool { return o.(map[string]any)["attribute_code"] == code })
		if item["value"] == nil || item["value"] == "" {
			continue
		}
		value := item["value"]
		if slices.Contains([]any{"price", "special_price", "cost", "msrp"}, code) {
			n, _ := strconv.ParseFloat(fmt.Sprint(value), 64)
			value = fmt.Sprintf("%.6f", n)
		}
		if text, ok := value.(string); ok && strings.HasSuffix(fmt.Sprint(code), "_date") && len(text) == len("2006-01-02") {
			value = text + " 00:00:00"
		}
		out = append(out, map[string]any{"attribute_code": code, "value": value})
		if code == "special_price" && !slices.ContainsFunc(out, func(o any) bool { return o.(map[string]any)["attribute_code"] == "special_from_date" }) {
			out = append(out, map[string]any{"attribute_code": "special_from_date", "value": "2026-12-20 00:00:00"})
		}
	}
	return out
}

func realStoreRig(t *testing.T) (*API, *fakeMagento, func(kind, payload string) (string, error), func(q string, args ...any) string, func(id string)) {
	t.Helper()
	shop := &fakeMagento{products: map[string]map[string]any{"MARINA-CRN2001": realStoreProduct()}, merge: realStoreMerge}
	a, create, text, approve := magentoShopRig(t, shop, 0, false)
	return a, shop, create, text, approve
}

func realStoreAttribute(shop *fakeMagento, code string) any {
	shop.mu.Lock()
	defer shop.mu.Unlock()
	for _, item := range shop.products["MARINA-CRN2001"]["custom_attributes"].([]any) {
		if item.(map[string]any)["attribute_code"] == code {
			return item.(map[string]any)["value"]
		}
	}
	return nil
}

func setRealSpecialPrice(t *testing.T, a *API, create func(kind, payload string) (string, error), text func(q string, args ...any) string, approve func(id string)) string {
	t.Helper()
	reqID, err := create("magento.manage_catalog", magentoSpecialPrice("special-7000-real", "7000"))
	if err != nil {
		t.Fatalf("a special price of 7,000: %v", err)
	}
	approve(reqID)
	if err := a.ActionExecute(context.Background(), "org", reqID); err != nil {
		t.Fatalf("run: %v", err)
	}
	return text(`select payload->>'changeset_id' from action_request where id = $1::uuid`, reqID)
}

func TestSpecialPriceThatTheStoreReadsBackAsTextIsApplied(t *testing.T) {
	a, shop, create, text, approve := realStoreRig(t)
	changeset := setRealSpecialPrice(t, a, create, text, approve)
	if got := realStoreAttribute(shop, "special_price"); got != "7000.000000" {
		t.Fatalf("the store holds %v", got)
	}
	if got := realStoreAttribute(shop, "special_from_date"); got != "2026-12-20 00:00:00" {
		t.Fatalf("the store did not add the start date: %v", got)
	}
	if got := text(`select c.status || '|' || r.status || '|' || coalesce(r.error, '') from action_changeset c join action_changeset_row r on r.changeset_id = c.id where c.id = $1::uuid`, changeset); got != "applied|applied|" {
		t.Fatalf("change after the check: %s", got)
	}
}

func TestSameValueReadsOnlyFieldsWithAUnitAsNumbersOrDates(t *testing.T) {
	for _, c := range []struct {
		a, b any
		kind string
		want bool
	}{
		{"7000.000000", "7000", "number", true},
		{"7000.000000", 7000.0, "number", true},
		{"7000.50", "7000.5", "number", true},
		{"7000.0000000000000001", "7000", "number", false},
		{"7000.01", "7000", "number", false},
		{"7000.50", "7000.5", "", false},
		{"1.10", "1.1", "", false},
		{"00123", "123", "", false},
		{"2", 2.0, "", true},
		{"SKU-1.10", "SKU-1.10", "", true},
		{"2026-12-20", "2026-12-20 00:00:00", "", false},
		{"2027-01-20 00:00:00", "2027-01-20", "date", true},
		{"2027-01-20 18:30:00", "2027-01-20", "date", true},
		{"2027-01-21 00:00:00", "2027-01-20", "date", false},
		{"2027-01-20 00:00:00", "2027-01-20 00:00:00", "date", true},
		{"2027-01-20T00:00:00Z", "2027-01-20 00:00:00", "date", true},
		{"2027-01-20 00:00:00", "2027-01-20 09:00:00", "date", false},
		{"2027-01-20", "2027-01-20T04:00:00+04:00", "date", true},
		{"soon", "2027-01-20", "date", false},
		{nil, "", "", false},
	} {
		if got := sameValue(c.a, c.b, c.kind); got != c.want {
			t.Errorf("sameValue(%v, %v, %q) = %v", c.a, c.b, c.kind, got)
		}
	}
}

func specialEndDate(key, date string) string {
	return `{"operation":"product_update","scope":{"store":"default"},"idempotency_key":"` + key + `","rows":[{"entity_ref":"MARINA-CRN2001","path":{"sku":"MARINA-CRN2001"},"body":{"product":{"sku":"MARINA-CRN2001","custom_attributes":[{"value":"` + date + `","attribute_code":"special_to_date"}]}}}]}`
}

func TestSpecialPriceDatesHaveBusinessLabels(t *testing.T) {
	a, _, create, text, approve := realStoreRig(t)
	setRealSpecialPrice(t, a, create, text, approve)
	reqID, err := create("magento.manage_catalog", specialEndDate("special-end-label-20270120", "2027-01-20"))
	if err != nil {
		t.Fatalf("an end date: %v", err)
	}
	facts := realStoreFacts(t, a, text, reqID)
	if facts.Headline != "Change a product special price end date" || !slices.Equal(facts.Lines, []string{"Change the special price end date of MARINA-CRN2001 from no end date to 20 January 2027."}) {
		t.Fatalf("card: %q %q", facts.Headline, facts.Lines)
	}
}

func TestSpecialPriceEndDateThatTheStoreReadsBackWithATimeIsApplied(t *testing.T) {
	a, shop, create, text, approve := realStoreRig(t)
	setRealSpecialPrice(t, a, create, text, approve)
	reqID, err := create("magento.manage_catalog", specialEndDate("special-end-20270120", "2027-01-20"))
	if err != nil {
		t.Fatalf("an end date: %v", err)
	}
	if got := realStoreFacts(t, a, text, reqID).Lines; len(got) != 1 || !strings.HasSuffix(got[0], " to 20 January 2027.") {
		t.Fatalf("card: %q", got)
	}
	approve(reqID)
	if err := a.ActionExecute(context.Background(), "org", reqID); err != nil {
		t.Fatalf("run: %v", err)
	}
	if got := realStoreAttribute(shop, "special_to_date"); got != "2027-01-20 00:00:00" {
		t.Fatalf("the store holds %v", got)
	}
	changeset := text(`select payload->>'changeset_id' from action_request where id = $1::uuid`, reqID)
	if got := text(`select c.status || '|' || r.status || '|' || coalesce(r.error, '') from action_changeset c join action_changeset_row r on r.changeset_id = c.id where c.id = $1::uuid`, changeset); got != "applied|applied|" {
		t.Fatalf("change after the check: %s", got)
	}
}

func TestUndoOfASpecialPriceThatTheStoreHoldsIsAvailable(t *testing.T) {
	a, _, create, text, approve := realStoreRig(t)
	changeset := setRealSpecialPrice(t, a, create, text, approve)
	undoID, err := create("magento.undo_changeset", `{"entity_ref":"MARINA-CRN2001","idempotency_key":"undo-special-price-MARINA-CRN2001"}`)
	if err != nil {
		t.Fatalf("undo by the product: %v", err)
	}
	if got := text(`select payload->>'inverse_of' from action_request where id = $1::uuid`, undoID); got != changeset {
		t.Fatalf("the undo reverses %s, want %s", got, changeset)
	}
}

func realStoreFacts(t *testing.T, a *API, text func(q string, args ...any) string, id string) approvalFacts {
	t.Helper()
	payload, err := jsParse([]byte(text(`select payload::text from action_request where id = $1::uuid`, id)))
	if err != nil {
		t.Fatal(err)
	}
	return a.approvalFactsFor(context.Background(), "org", text(`select kind from action_request where id = $1::uuid`, id), payload)
}

func lastStoreBody(shop *fakeMagento) string {
	shop.mu.Lock()
	defer shop.mu.Unlock()
	return jsStringify(jsValueOf(shop.calls[len(shop.calls)-1]["body"]), false)
}

func TestUndoOfASpecialPriceClearsTheStartDateThatTheStoreAdded(t *testing.T) {
	a, shop, create, text, approve := realStoreRig(t)
	setRealSpecialPrice(t, a, create, text, approve)
	undoID, err := create("magento.undo_changeset", `{"entity_ref":"MARINA-CRN2001","idempotency_key":"undo-special-price-MARINA-CRN2001"}`)
	if err != nil {
		t.Fatalf("undo: %v", err)
	}
	facts := realStoreFacts(t, a, text, undoID)
	if facts.Headline != "Undo a product special price change" || !slices.Equal(facts.Lines, []string{"Remove the special price of MARINA-CRN2001."}) {
		t.Fatalf("undo card: %q %q", facts.Headline, facts.Lines)
	}
	inverse := text(`select payload->>'changeset_id' from action_request where id = $1::uuid`, undoID)
	if got := text(`select coalesce(projected_exposure::text, 'none') from action_changeset where id = $1::uuid`, inverse); got != "none" {
		t.Fatalf("the undo counts %s toward the limits", got)
	}
	approve(undoID)
	if err := a.ActionExecute(context.Background(), "org", undoID); err != nil {
		t.Fatalf("undo run: %v", err)
	}
	if got := lastStoreBody(shop); got != `{"product":{"custom_attributes":[{"attribute_code":"special_price","value":null},{"attribute_code":"special_from_date","value":null}],"sku":"MARINA-CRN2001"}}` {
		t.Fatalf("the undo sent %s", got)
	}
	if got := text(`select status from action_changeset where id = $1::uuid`, inverse); got != "applied" {
		t.Fatalf("undo status: %s", got)
	}
	for _, code := range []string{"special_price", "special_from_date"} {
		if got := realStoreAttribute(shop, code); got != nil {
			t.Fatalf("the store keeps the %s: %v", code, got)
		}
	}
	if realStoreAttribute(shop, "marina_finish") != "Polished" || realStoreAttribute(shop, "category_ids") == nil {
		t.Fatal("the undo removed an attribute that it did not name")
	}
}

func TestRemovingASpecialPriceCountsTheMoveBackToThePrice(t *testing.T) {
	a, shop, create, text, approve := realStoreRig(t)
	setRealSpecialPrice(t, a, create, text, approve)
	reqID, err := create("magento.manage_catalog", `{"operation":"product_update","scope":{"store":"default"},"idempotency_key":"clear-special-price-MARINA-CRN2001-20261220","rows":[{"entity_ref":"MARINA-CRN2001","path":{"sku":"MARINA-CRN2001"},"body":{"product":{"sku":"MARINA-CRN2001","custom_attributes":[{"value":null,"attribute_code":"special_price"}]}}}]}`)
	if err != nil {
		t.Fatalf("remove the special price of 7,000 on a price of 7,700: %v", err)
	}
	changeset := text(`select payload->>'changeset_id' from action_request where id = $1::uuid`, reqID)
	if got := text(`select projected_exposure::float8::text from action_changeset where id = $1::uuid`, changeset); got != "700" {
		t.Fatalf("recorded change: %s, want 700", got)
	}
	if got := realStoreFacts(t, a, text, reqID).Lines; !slices.Equal(got, []string{"Remove the special price of MARINA-CRN2001."}) {
		t.Fatalf("card: %q", got)
	}
	approve(reqID)
	if err := a.ActionExecute(context.Background(), "org", reqID); err != nil {
		t.Fatalf("run: %v", err)
	}
	if got := lastStoreBody(shop); got != `{"product":{"custom_attributes":[{"attribute_code":"special_price","value":null},{"attribute_code":"special_from_date","value":null}],"sku":"MARINA-CRN2001"}}` {
		t.Fatalf("the change sent %s", got)
	}
	if got := text(`select status from action_changeset where id = $1::uuid`, changeset); got != "applied" {
		t.Fatalf("status: %s", got)
	}
}

func TestSpecialPriceDeleteNamesThePartAndNeedsABody(t *testing.T) {
	a, _, create, text, _ := realStoreRig(t)
	_, err := create("magento.manage_catalog", `{"operation":"special_prices_delete","scope":{"store":"default"},"idempotency_key":"remove-special-price-MARINA-CRN2001-final","rows":[{"entity_ref":"MARINA-CRN2001","path":{"sku":"MARINA-CRN2001"},"body":{}}]}`)
	if err == nil || !strings.Contains(err.Error(), "Each row of special_prices_delete needs a body with the values to send. The body may hold: prices.sku,") {
		t.Fatalf("an empty body: %v", err)
	}
	reqID, err := create("magento.manage_catalog", `{"operation":"special_prices_delete","scope":{"store":"default"},"idempotency_key":"remove-special-price-MARINA-CRN2001-body","rows":[{"entity_ref":"MARINA-CRN2001","path":{},"body":{"prices":[{"sku":"MARINA-CRN2001","price":900,"store_id":0}]}}]}`)
	if err != nil {
		t.Fatal(err)
	}
	facts := realStoreFacts(t, a, text, reqID)
	if facts.Headline != "Remove a special price" || !slices.Equal(facts.Lines, []string{"Remove the special price of MARINA-CRN2001."}) {
		t.Fatalf("card: %q %q", facts.Headline, facts.Lines)
	}
}

func TestTheSameProposalWaitsOnceInAThread(t *testing.T) {
	a, _, _, text, _ := realStoreRig(t)
	thread := text(`insert into work_thread (org_id, title, channel) values ('org', 'price', 'web') returning id::text`)
	other := text(`insert into work_thread (org_id, title, channel) values ('org', 'other', 'web') returning id::text`)
	run := func(thread string) string {
		return text(`insert into work_run (org_id, thread_id, backend, actor_user_id, actor_role) values ('org', $1::uuid, 'ax', 'member', 'member') returning id::text`, thread)
	}
	first, second, elsewhere := run(thread), run(thread), run(other)
	propose := func(runID, key, operation string) error {
		in, _ := jsParse([]byte(`{"orgId":"org","scope":"external","kind":"magento.manage_catalog","status":"pending_approval","summary":"test","workRunId":"` + runID +
			`","payload":{"operation":"` + operation + `","scope":{"store":"default"},"idempotency_key":"` + key +
			`","rows":[{"entity_ref":"MARINA-CRN2001","path":{"sku":"MARINA-CRN2001"},"body":{"product":{"sku":"MARINA-CRN2001","custom_attributes":[{"attribute_code":"special_price","value":"7000"}]}}}]}}`))
		_, err := a.createActionRequestInGo(context.Background(), in.(*jsObj))
		return err
	}
	if err := propose(first, "test-key-12345", "test"); err == nil || !strings.HasPrefix(err.Error(), "Magento has no operation test here. Use one of these operations: base_prices_set, category_create,") {
		t.Fatalf("an unknown operation: %v", err)
	}
	if err := propose(first, "special-7000-a", "product_update"); err != nil {
		t.Fatal(err)
	}
	if err := propose(second, "special-7000-b", "product_update"); err == nil || err.Error() != "The same change already waits for the user's decision on the card. Say that it waits for their decision on the card, and end your turn." {
		t.Fatalf("the same change again: %v", err)
	}
	if got := text(`select count(*) from action_request where org_id = 'org' and status = 'pending_approval'`); got != "1" {
		t.Fatalf("waiting proposals: %s", got)
	}
	if err := propose(elsewhere, "special-7000-c", "product_update"); err != nil {
		t.Fatalf("the same change in another conversation: %v", err)
	}
	for i, decided := range []string{"rejected", "approved", "executed", "failed"} {
		text(`update action_request r set status = $1 from work_run w where w.id = r.work_run_id and w.thread_id = $2::uuid and r.status = 'pending_approval' returning r.id::text`, decided, thread)
		if err := propose(second, fmt.Sprintf("special-7000-after-%d", i), "product_update"); err != nil {
			t.Fatalf("the same change after the first was %s: %v", decided, err)
		}
	}
}

func TestTheSameRemovalWaitsOnceInAThread(t *testing.T) {
	a, _, create, text, approve := realStoreRig(t)
	setRealSpecialPrice(t, a, create, text, approve)
	thread := text(`insert into work_thread (org_id, title, channel) values ('org', 'price', 'web') returning id::text`)
	run := func() string {
		return text(`insert into work_run (org_id, thread_id, backend, actor_user_id, actor_role) values ('org', $1::uuid, 'ax', 'member', 'member') returning id::text`, thread)
	}
	propose := func(runID, key string) error {
		in, _ := jsParse([]byte(`{"orgId":"org","scope":"external","kind":"magento.manage_catalog","status":"pending_approval","summary":"test","workRunId":"` + runID +
			`","payload":{"operation":"product_update","scope":{"store":"default"},"idempotency_key":"` + key +
			`","rows":[{"entity_ref":"MARINA-CRN2001","path":{"sku":"MARINA-CRN2001"},"body":{"product":{"sku":"MARINA-CRN2001","custom_attributes":[{"attribute_code":"special_price","value":null}]}}}]}}`))
		_, err := a.createActionRequestInGo(context.Background(), in.(*jsObj))
		return err
	}
	if err := propose(run(), "remove-special-a"); err != nil {
		t.Fatal(err)
	}
	if got := text(`select count(*) from action_changeset_row where after_image::text like '%special_from_date%'`); got != "1" {
		t.Fatalf("prepared rows that clear the start date: %s", got)
	}
	if err := propose(run(), "remove-special-b"); err == nil || err.Error() != "The same change already waits for the user's decision on the card. Say that it waits for their decision on the card, and end your turn." {
		t.Fatalf("the same removal again: %v", err)
	}
}

func TestAChangeThatChangesNothingIsRefused(t *testing.T) {
	a, _, create, text, approve := realStoreRig(t)
	setRealSpecialPrice(t, a, create, text, approve)
	before := text(`select count(*) from action_changeset`)
	_, err := create("magento.manage_catalog", magentoSpecialPrice("special-7000-again", "7000"))
	if err == nil || err.Error() != "MARINA-CRN2001 already has a special price of AED\u00a07,000.00. Nothing needs to change." {
		t.Fatalf("the same special price again: %v", err)
	}
	_, err = create("magento.manage_catalog", specialEndDate("special-end-none", ""))
	if err == nil || err.Error() != "MARINA-CRN2001 already has no end date. Nothing needs to change." {
		t.Fatalf("no end date again: %v", err)
	}
	if got := text(`select count(*) from action_changeset`); got != before {
		t.Fatalf("change sets: %s, want %s", got, before)
	}
}

func TestACardListsOnlyTheItemsThatChange(t *testing.T) {
	a, shop, create, text, approve := realStoreRig(t)
	other := realStoreProduct()
	other["id"], other["sku"] = 2056.0, "MARINA-CRN2002"
	shop.mu.Lock()
	shop.products["MARINA-CRN2002"] = other
	shop.mu.Unlock()
	setRealSpecialPrice(t, a, create, text, approve)
	reqID, err := create("magento.manage_catalog", `{"operation":"product_update","scope":{"store":"default"},"idempotency_key":"special-and-end-20270120","rows":[{"entity_ref":"MARINA-CRN2001","path":{"sku":"MARINA-CRN2001"},"body":{"product":{"sku":"MARINA-CRN2001","custom_attributes":[{"attribute_code":"special_price","value":"7000"},{"attribute_code":"special_to_date","value":"2027-01-20"}]}}}]}`)
	if err != nil {
		t.Fatalf("the same special price with an end date: %v", err)
	}
	if got := realStoreFacts(t, a, text, reqID).Lines; !slices.Equal(got, []string{"Change the special price end date of MARINA-CRN2001 from no end date to 20 January 2027."}) {
		t.Fatalf("card: %q", got)
	}
	reqID, err = create("magento.manage_catalog", `{"operation":"product_update","scope":{"store":"default"},"idempotency_key":"special-two-products","rows":[`+
		`{"entity_ref":"MARINA-CRN2001","path":{"sku":"MARINA-CRN2001"},"body":{"product":{"sku":"MARINA-CRN2001","custom_attributes":[{"attribute_code":"special_price","value":"7000"}]}}},`+
		`{"entity_ref":"MARINA-CRN2002","path":{"sku":"MARINA-CRN2002"},"body":{"product":{"sku":"MARINA-CRN2002","custom_attributes":[{"attribute_code":"special_price","value":"7000"}]}}}]}`)
	if err != nil {
		t.Fatalf("two products, one with this special price: %v", err)
	}
	if got := realStoreFacts(t, a, text, reqID).Lines; !slices.Equal(got, []string{"Change the special price of MARINA-CRN2002 from no special price to AED\u00a07,000.00."}) {
		t.Fatalf("card: %q", got)
	}
	changeset := text(`select payload->>'changeset_id' from action_request where id = $1::uuid`, reqID)
	if got := text(`select string_agg(entity_ref, ',') from action_changeset_row where changeset_id = $1::uuid`, changeset); got != "MARINA-CRN2002" {
		t.Fatalf("rows: %s", got)
	}
}
