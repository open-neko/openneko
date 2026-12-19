package webfront

import (
	"slices"
	"testing"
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
	f := buildApprovalFacts("shop.manage_catalog", price, nil, nil)
	if f.Headline != "Change a product price" || !f.Plain || !slices.Equal(f.Lines, []string{"Change the price of SKU-1 from 7,700 to 7,854."}) {
		t.Errorf("price %+v", f)
	}
	undo := parse(`{"inverse_of":"c1","preview":{"entity_type":"product","rows":[{"entity_ref":"SKU-1","before":{"sku":"SKU-1","price":7854},"after":{"sku":"SKU-1","price":7700}}]}}`)
	if f = buildApprovalFacts("shop.undo_changeset", undo, nil, nil); f.Headline != "Undo a product price change" ||
		!slices.Equal(f.Lines, []string{"Change the price of SKU-1 from 7,854 to 7,700."}) {
		t.Errorf("undo %+v", f)
	}
	many := parse(`{"preview":{"entity_type":"source_item","rows":[{"entity_ref":"A","before":{"quantity":1.5,"status":true},"after":{"quantity":3,"status":false}},
		{"entity_ref":"B","attributes":["quantity"],"data_minimized":true}]}}`)
	if f = buildApprovalFacts("shop.manage_inventory", many, nil, nil); f.Headline != "Change 2 source items" ||
		!slices.Equal(f.Lines, []string{"Change A: quantity from 1.5 to 3; status from yes to no.", "Change the source item B."}) {
		t.Errorf("many %+v", f)
	}
	create := parse(`{"preview":{"entity_type":"order","effect":"create","rows":[{"entity_ref":"O-1","after":{"name":"x"}}]}}`)
	if f = buildApprovalFacts("shop.manage_orders", create, nil, nil); f.Headline != "Add an order" || f.Lines[0] != "Add the order O-1." {
		t.Errorf("create %+v", f)
	}
	if f = buildApprovalFacts("shop.manage_catalog", parse(`{"preview":{"row_count":1}}`), nil, nil); f.Plain || f.Headline != "Shop manage catalog" {
		t.Errorf("no rows %+v", f)
	}

	op := &changesetOperation{EntityType: "product", BodyKey: "product"}
	row := changesetStoredRow{entityRef: "SKU-1", before: asJSObj(parse(`{"sku":"SKU-1","price":7700,"name":"Table"}`)),
		after: asJSObj(parse(`{"product":{"sku":"SKU-1","price":7854}}`))}
	if got := changesetDoneMessage(op, []changesetStoredRow{row}, false); got != "The price of SKU-1 is now 7,854." {
		t.Errorf("done %q", got)
	}
	if got := changesetDoneMessage(op, []changesetStoredRow{row}, true); got != "OpenNeko applied the change." {
		t.Errorf("minimized %q", got)
	}
	if got := changesetDoneMessage(op, []changesetStoredRow{row, row}, false); got != "OpenNeko applied all 2 changes." {
		t.Errorf("rows %q", got)
	}
}
