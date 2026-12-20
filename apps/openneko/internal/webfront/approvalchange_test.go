package webfront

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/open-neko/neko/apps/openneko/internal/testpg"
)

func TestChangesetFactsUseBusinessWords(t *testing.T) {
	parse := func(s string) any {
		v, err := jsParse([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	price := parse(`{"operation":"product_update","idempotency_key":"k-12345678","preview":{"entity_type":"product","effect":"",
		"caps":{"caps":{"maxCouponCount":500}},"rows":[{"entity_ref":"SKU-1","before":{"sku":"SKU-1","price":7700},"after":{"sku":"SKU-1","price":7854}}]}}`)
	f := buildApprovalFacts("shop.manage_catalog", price, approvalEnv{})
	if f.Headline != "Change a product price" || !f.Plain || !slices.Equal(f.Lines, []string{"Change the price of SKU-1 from 7,700 to 7,854."}) {
		t.Errorf("price %+v", f)
	}
	undo := parse(`{"inverse_of":"c1","preview":{"entity_type":"product","rows":[{"entity_ref":"SKU-1","before":{"sku":"SKU-1","price":7854},"after":{"sku":"SKU-1","price":7700}}]}}`)
	if f = buildApprovalFacts("shop.undo_changeset", undo, approvalEnv{}); f.Headline != "Undo a product price change" ||
		!slices.Equal(f.Lines, []string{"Restore the price of SKU-1 to 7,700."}) {
		t.Errorf("undo %+v", f)
	}
	undoMoney := parse(`{"inverse_of":"c1","preview":{"entity_type":"product",
		"units":{"price":{"unit":"money","currency":"EUR"}},"rows":[{"entity_ref":"SKU-1","before":{"price":7854,"name":"B"},"after":{"price":7700,"name":"A"}}]}}`)
	if f = buildApprovalFacts("shop.undo_changeset", undoMoney, approvalEnv{}); f.Headline != "Undo a product change" || !slices.Equal(f.Lines,
		[]string{"Restore SKU-1: price to €7,700.00; name to A."}) {
		t.Errorf("undo with money %+v", f)
	}
	many := parse(`{"preview":{"entity_type":"source_item","rows":[{"entity_ref":"A","before":{"quantity":1.5,"status":true},"after":{"quantity":3,"status":false}},
		{"entity_ref":"B","attributes":["quantity"],"data_minimized":true}]}}`)
	if f = buildApprovalFacts("shop.manage_inventory", many, approvalEnv{}); f.Headline != "Change 2 source items" ||
		!slices.Equal(f.Lines, []string{"Change A: quantity from 1.5 to 3; status from yes to no.", "Change the source item B."}) {
		t.Errorf("many %+v", f)
	}
	create := parse(`{"preview":{"entity_type":"order","effect":"create","rows":[{"entity_ref":"O-1","after":{"name":"x"}}]}}`)
	if f = buildApprovalFacts("shop.manage_orders", create, approvalEnv{}); f.Headline != "Add an order" || f.Lines[0] != "Add the order O-1." {
		t.Errorf("create %+v", f)
	}
	if f = buildApprovalFacts("shop.manage_catalog", parse(`{"preview":{"row_count":1}}`), approvalEnv{}); f.Plain || f.Headline != "Shop manage catalog" {
		t.Errorf("no rows %+v", f)
	}

	op := &changesetOperation{EntityType: "product", BodyKey: "product"}
	row := changesetStoredRow{entityRef: "SKU-1", before: asJSObj(parse(`{"sku":"SKU-1","price":7700,"name":"Table"}`)),
		after: asJSObj(parse(`{"product":{"sku":"SKU-1","price":7854}}`))}
	if got := changesetDoneMessage(op, []changesetStoredRow{row}, false, nil); got != "The price of SKU-1 is now 7,854." {
		t.Errorf("done %q", got)
	}
	if got := changesetDoneMessage(op, []changesetStoredRow{row}, true, nil); got != "OpenNeko applied the change." {
		t.Errorf("minimized %q", got)
	}
	if got := changesetDoneMessage(op, []changesetStoredRow{row, row}, false, nil); got != "OpenNeko applied all 2 changes." {
		t.Errorf("rows %q", got)
	}
}

func TestChangesetFactsShowMoneyAsMoney(t *testing.T) {
	parse := func(s string) any {
		v, err := jsParse([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	op := &changesetOperation{EntityType: "product", BodyKey: "product", Units: map[string]changesetUnit{
		"price":         {Unit: "money", CurrencyInput: "shop.currency"},
		"cost":          {Unit: "money", CurrencyField: "currency_code"},
		"markup":        {Unit: "percent"},
		"stock":         {Unit: "count"},
		"discount":      {Unit: "money", CurrencyInput: "shop.currency"},
		"discount_type": {Unit: "count"},
	}}
	op.Units["discount"] = changesetUnit{Unit: "money", CurrencyInput: "shop.currency", UnitBy: &struct {
		Field  string            `json:"field"`
		Values map[string]string `json:"values"`
	}{Field: "discount_type", Values: map[string]string{"by_percent": "percent"}}}
	units := changesetUnits(op, map[string]any{"shop.currency": "eur"})
	payload := jsObjOf("preview", jsObjOf("entity_type", "product", "units", units, "rows", []any{
		parse(`{"entity_ref":"SKU-1","before":{"sku":"SKU-1","price":7900},"after":{"sku":"SKU-1","price":7979}}`),
		parse(`{"entity_ref":"SKU-2","before":{"cost":"12.5","currency_code":"usd","markup":12.5,"stock":1200},"after":{"cost":"13","currency_code":"usd","markup":15,"stock":1500}}`),
		parse(`{"entity_ref":"SKU-3","before":{"discount":10,"discount_type":"by_percent"},"after":{"discount":20,"discount_type":"by_percent"}}`),
		parse(`{"entity_ref":"SKU-4","before":{"discount":10,"discount_type":"by_fixed"},"after":{"discount":20,"discount_type":"by_fixed"}}`),
		parse(`{"entity_ref":"SKU-5","after":{"prices":[{"sku":"SKU-5","price":19215}]}}`),
	}))
	f := buildApprovalFacts("shop.manage_catalog", payload, approvalEnv{})
	want := []string{
		"Change the price of SKU-1 from €7,900.00 to €7,979.00.",
		"Change SKU-2: cost from $12.50 to $13.00; markup from 12.5% to 15%; stock from 1,200 to 1,500.",
		"Change the discount of SKU-3 from 10% to 20%.",
		"Change the discount of SKU-4 from €10.00 to €20.00.",
		"Set the prices of SKU-5 to €19,215.00.",
	}
	if !slices.Equal(f.Lines, want) {
		t.Errorf("lines %q", f.Lines)
	}
	plain := jsObjOf("preview", jsObjOf("entity_type", "product", "units", changesetUnits(op, nil), "rows", []any{
		parse(`{"entity_ref":"SKU-1","before":{"price":7900},"after":{"price":7979}}`)}))
	if f = buildApprovalFacts("shop.manage_catalog", plain, approvalEnv{}); !slices.Equal(f.Lines, []string{"Change the price of SKU-1 from 7,900 to 7,979."}) {
		t.Errorf("no currency %q", f.Lines)
	}
	row := changesetStoredRow{entityRef: "SKU-1", before: asJSObj(parse(`{"sku":"SKU-1","price":7700}`)),
		after: asJSObj(parse(`{"product":{"sku":"SKU-1","price":7854}}`))}
	if got := changesetDoneMessage(op, []changesetStoredRow{row}, false, units); got != "The price of SKU-1 is now €7,854.00." {
		t.Errorf("done %q", got)
	}
	aed := changesetUnits(op, map[string]any{"shop.currency": "AED"})
	if got := changesetDoneMessage(op, []changesetStoredRow{row}, false, aed); got != "The price of SKU-1 is now AED\u00a07,854.00." {
		t.Errorf("done in a currency with no symbol %q", got)
	}
	body := parse(`{"product":{"price":7979}}`)
	for _, u := range []*jsObj{units, aed} {
		if n, bad := unmatchedAgentNumber(body, []string{"The new price is " + changeFormat{units: u}.value("price", 7979.0) + "."}); bad {
			t.Errorf("the number guard refused the formatted amount %q", n)
		}
	}
}

func TestChangeTimeStaysTrueInAnyZone(t *testing.T) {
	at := time.Date(2026, 12, 19, 9, 44, 0, 0, time.FixedZone("EST", -5*3600))
	if got := changeTime(at); got != "Dec 19, 2026 at 2:44 PM UTC" {
		t.Errorf("change time %q", got)
	}
}

func TestHandoffFactsUseBusinessWords(t *testing.T) {
	payload, err := jsParse([]byte(`{"handoff_kind":"online_refund","entity_ref":"000000077",
		"draft":{"amount":500,"currency":"aed","reason":"Customer refund request","order_id":77,"customer_email":"a@outside.test"},
		"evidence":{"total_paid":22170,"customer_email":"a@outside.test"}}`))
	if err != nil {
		t.Fatal(err)
	}
	env := approvalEnv{handoffs: map[string][]string{"shop.financial_handoff": {"online_refund"}},
		records: map[string]map[string]string{"shop.financial_handoff": {"online_refund": "order"}}}
	f := buildApprovalFacts("shop.financial_handoff", payload, env)
	want := []string{"A person does this task for order 000000077. OpenNeko changes nothing.", "Amount: " + changeMoney(500, "AED"), "Reason: Customer refund request"}
	if f.Headline != "Hand off the online refund" || !f.Plain || len(f.Flags) != 0 || !slices.Equal(f.Lines, want) {
		t.Errorf("handoff %+v", f)
	}
	for kind, env := range map[string]approvalEnv{
		"shop.manage_catalog":    {handoffs: map[string][]string{"shop.financial_handoff": {"online_refund"}}},
		"shop.financial_handoff": {handoffs: map[string][]string{"shop.financial_handoff": {"offline_refund"}}},
	} {
		if f := buildApprovalFacts(kind, payload, env); f.Plain || strings.HasPrefix(f.Headline, "Hand off") {
			t.Errorf("%s shows a handoff card that its pack does not declare: %+v", kind, f)
		}
	}
}

func TestHandoffCardNeedsAnInstalledHandoffAction(t *testing.T) {
	db := testpg.Migrated(t)
	seedOrg(t, db)
	seed(t, db, `insert into pack_action_definition (org_id, kind, description, definition, definition_hash, enabled) values
		('org', 'shop.financial_handoff', 'Hand off', '{"kind":"shop.financial_handoff","adapter":{"kind":"handoff","handoffKinds":["online_refund"],"recordLabels":{"online_refund":"order"}}}', 'h1', true),
		('org', 'shop.manage_catalog', 'Catalog', '{"kind":"shop.manage_catalog","adapter":{"kind":"changeset","operations":{"op":{}}}}', 'h2', true)`)
	a := &API{DB: db}
	payload, err := jsParse([]byte(`{"handoff_kind":"online_refund","entity_ref":"77","draft":{"amount":5},"evidence":{"total_paid":9}}`))
	if err != nil {
		t.Fatal(err)
	}
	if f := a.approvalFactsFor(t.Context(), "org", "shop.financial_handoff", payload); f.Headline != "Hand off the online refund" ||
		f.Lines[0] != "A person does this task for order 77. OpenNeko changes nothing." {
		t.Errorf("installed handoff: %+v", f)
	}
	if f := a.approvalFactsFor(t.Context(), "org", "shop.manage_catalog", payload); strings.HasPrefix(f.Headline, "Hand off") {
		t.Errorf("a change set action shows a handoff card: %+v", f)
	}
}

func TestChangesetFactsNameTheKeyedItemThatChanges(t *testing.T) {
	op := magentoPackOperation(t, "magentoUpdateProduct")
	units := changesetUnits(op, map[string]any{"magento.base_currency": "AED"})
	before := `{"sku":"MARINA-CRN2001","custom_attributes":[{"attribute_code":"image","value":"/M/A/MARINA-CRN2001.jpg"},{"attribute_code":"small_image","value":"/M/A/MARINA-CRN2001.jpg"},{"attribute_code":"thumbnail","value":"/M/A/MARINA-CRN2001.jpg"},{"attribute_code":"tax_class_id","value":"2"}%s]}`
	card := func(stored string) []string {
		row, err := jsParse([]byte(`{"entity_ref":"MARINA-CRN2001","before":` + fmt.Sprintf(before, stored) +
			`,"after":{"sku":"MARINA-CRN2001","custom_attributes":[{"attribute_code":"special_price","value":"7000"}]}}`))
		if err != nil {
			t.Fatal(err)
		}
		return buildApprovalFacts("magento.manage_catalog", jsObjOf("preview", jsObjOf("entity_type", "product", "units", units, "rows", []any{row})), approvalEnv{}).Lines
	}
	if got := card(`,{"attribute_code":"special_price","value":"7700.000000"}`); !slices.Equal(got, []string{"Change the special price of MARINA-CRN2001 from AED\u00a07,700.00 to AED\u00a07,000.00."}) {
		t.Errorf("stored special price: %q", got)
	}
	if got := card(``); !slices.Equal(got, []string{"Change the special price of MARINA-CRN2001 from no special price to AED\u00a07,000.00."}) {
		t.Errorf("no special price: %q", got)
	}
}

func TestHandoffToolAnswerSaysNothingIsSent(t *testing.T) {
	be := &fakeTools{replies: map[string]fakeReply{
		"evaluateActionPolicy": {value: jsObjOf("decision", "ask", "policy", jsObjOf("name", "Ask first"))},
		"createActionRequest": {value: jsObjOf("id", "r1", "facts", jsObjOf("handoff", true,
			"lines", []any{"A person does this task for order 000000077. OpenNeko changes nothing."}))},
	}}
	b := turnBinding{OrgID: "org", PackActions: []packActionDescriptor{{Kind: "shop.financial_handoff", Description: "Hand off.", DefaultMode: "ask"}}}
	s, err := turnTools(b, be, []string{"neko_pack_actions"})
	if err != nil {
		t.Fatal(err)
	}
	out, _ := callTool(t, s, "pack_actions_shop_financial_handoff", map[string]any{"intent": "Refund order 77", "payload": map[string]any{"handoff_kind": "online_refund"}})
	if !strings.Contains(out, handoffNote) {
		t.Fatalf("handoff answer: %s", out)
	}
	be.replies["createActionRequest"] = fakeReply{value: jsObjOf("id", "r2", "facts", jsObjOf("lines", []any{"Change the price of A."}))}
	if out, _ = callTool(t, s, "pack_actions_shop_financial_handoff", map[string]any{"intent": "Change A"}); strings.Contains(out, handoffNote) {
		t.Fatalf("a change answer holds the handoff note: %s", out)
	}
}
