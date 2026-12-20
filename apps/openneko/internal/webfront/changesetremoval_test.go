package webfront

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"testing"
)

func decimalStoreMerge(keepZero bool) func(stored, sent any) any {
	return func(stored, sent any) any {
		out, _ := stored.([]any)
		for _, s := range sent.([]any) {
			item := s.(map[string]any)
			code := item["attribute_code"]
			decimal := slices.Contains([]any{"price", "special_price", "cost", "msrp"}, code)
			out = slices.DeleteFunc(out, func(o any) bool { return o.(map[string]any)["attribute_code"] == code })
			value := item["value"]
			switch {
			case value == nil && !(keepZero && decimal):
				continue
			case value == "" && !decimal:
				continue
			case decimal:
				n, _ := strconv.ParseFloat(fmt.Sprint(value), 64)
				value = fmt.Sprintf("%.6f", n)
			}
			out = append(out, map[string]any{"attribute_code": code, "value": value})
			if code == "special_price" && !slices.ContainsFunc(out, func(o any) bool { return o.(map[string]any)["attribute_code"] == "special_from_date" }) {
				out = append(out, map[string]any{"attribute_code": "special_from_date", "value": "2026-12-20 00:00:00"})
			}
		}
		return out
	}
}

const removeSpecialPriceAsSent = `{"operation":"product_update","scope":{"store":"default"},"idempotency_key":"remove-special-price-MARINA-CRN2001","rows":[{"entity_ref":"MARINA-CRN2001","path":{"sku":"MARINA-CRN2001"},"body":{"product":{"sku":"MARINA-CRN2001","custom_attributes":[{"value":"","attribute_code":"special_price"},{"value":"","attribute_code":"special_from_date"}]}}}]}`

func removeRealSpecialPrice(t *testing.T, keepZero bool) (*fakeMagento, func(q string, args ...any) string, string) {
	t.Helper()
	shop := &fakeMagento{products: map[string]map[string]any{"MARINA-CRN2001": realStoreProduct()}, merge: decimalStoreMerge(keepZero)}
	a, create, text, approve := magentoShopRig(t, shop, 0, false)
	setRealSpecialPrice(t, a, create, text, approve)
	reqID, err := create("magento.manage_catalog", removeSpecialPriceAsSent)
	if err != nil {
		t.Fatalf("remove the special price: %v", err)
	}
	approve(reqID)
	if err := a.ActionExecute(context.Background(), "org", reqID); err != nil {
		t.Fatalf("run: %v", err)
	}
	return shop, text, text(`select payload->>'changeset_id' from action_request where id = $1::uuid`, reqID)
}

func TestRemovingASpecialPriceSendsNullSoTheStoreDropsIt(t *testing.T) {
	shop, text, changeset := removeRealSpecialPrice(t, false)
	if got := lastStoreBody(shop); got != `{"product":{"custom_attributes":[{"attribute_code":"special_price","value":null},{"attribute_code":"special_from_date","value":null}],"sku":"MARINA-CRN2001"}}` {
		t.Fatalf("the change sent %s", got)
	}
	if got := realStoreAttribute(shop, "special_price"); got != nil {
		t.Fatalf("the store holds a special price of %v", got)
	}
	if got := text(`select c.status || '|' || r.status from action_changeset c join action_changeset_row r on r.changeset_id = c.id where c.id = $1::uuid`, changeset); got != "applied|applied" {
		t.Fatalf("status: %s", got)
	}
}

func TestAZeroThatTheStoreKeepsAfterARemovalNeedsChecking(t *testing.T) {
	shop, text, changeset := removeRealSpecialPrice(t, true)
	if got := realStoreAttribute(shop, "special_price"); got != "0.000000" {
		t.Fatalf("the store holds %v", got)
	}
	if got := text(`select c.status || '|' || r.status || '|' || r.error from action_changeset c join action_changeset_row r on r.changeset_id = c.id where c.id = $1::uuid`, changeset); got !=
		"reconcile_required|reconcile_required|The store still holds a special price of AED\u00a00.00 for MARINA-CRN2001. Check the product in the store." {
		t.Fatalf("status: %q", got)
	}
}

func TestARemovedItemIsAbsentNullOrEmptyButNotZero(t *testing.T) {
	op := &changesetOperation{Units: map[string]changesetUnit{"value": {Unit: "money", In: []changesetMoneyList{{
		List: "custom_attributes", Key: "attribute_code", Codes: []string{"special_price"}, Clear: "null"}}}}}
	keyed := changesetKeyedLists(op)
	expected := jsObjOf("custom_attributes", []any{jsObjOf("attribute_code", "special_price", "value", nil)})
	for _, c := range []struct {
		held any
		want bool
	}{
		{nil, true},
		{jsObjOf("attribute_code", "special_price", "value", nil), true},
		{jsObjOf("attribute_code", "special_price", "value", ""), true},
		{jsObjOf("attribute_code", "special_price", "value", "0.000000"), false},
		{jsObjOf("attribute_code", "special_price", "value", 0.0), false},
	} {
		items := []any{jsObjOf("attribute_code", "image", "value", "a.jpg")}
		if c.held != nil {
			items = append(items, c.held)
		}
		if got := keyed.contains(jsObjOf("custom_attributes", items), expected, nil); got != c.want {
			t.Errorf("the record holds %v: removed %v, want %v", jsStringify(c.held, false), got, c.want)
		}
	}
}
