package webfront

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"testing"

	"github.com/open-neko/neko/apps/openneko/internal/packs"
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

type removalRig struct {
	f                *Front
	a                *API
	shop             *fakeMagento
	create           func(kind, payload string) (string, error)
	text             func(q string, args ...any) string
	approve          func(id string)
	request, changes string
}

func removeRealSpecialPrice(t *testing.T, keepZero bool) removalRig {
	t.Helper()
	shop := &fakeMagento{products: map[string]map[string]any{"MARINA-CRN2001": realStoreProduct()}, merge: decimalStoreMerge(keepZero)}
	f, create, text, approve := magentoShopFront(t, shop, 0, false)
	a := f.API
	setRealSpecialPrice(t, a, create, text, approve)
	reqID, err := create("magento.manage_catalog", removeSpecialPriceAsSent)
	if err != nil {
		t.Fatalf("remove the special price: %v", err)
	}
	approve(reqID)
	if err := a.ActionExecute(context.Background(), "org", reqID); err != nil {
		t.Fatalf("run: %v", err)
	}
	return removalRig{f: f, a: a, shop: shop, create: create, text: text, approve: approve, request: reqID,
		changes: text(`select payload->>'changeset_id' from action_request where id = $1::uuid`, reqID)}
}

func TestRemovingASpecialPriceSendsNullSoTheStoreDropsIt(t *testing.T) {
	r := removeRealSpecialPrice(t, false)
	shop, text, changeset := r.shop, r.text, r.changes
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
	r := removeRealSpecialPrice(t, true)
	shop, text, changeset := r.shop, r.text, r.changes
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

func TestTheUndoOfARemovalCountsNothing(t *testing.T) {
	r := removeRealSpecialPrice(t, false)
	undoID, err := r.create("magento.undo_changeset", `{"entity_ref":"MARINA-CRN2001","idempotency_key":"undo-remove-special-price-MARINA-CRN2001"}`)
	if err != nil {
		t.Fatalf("undo: %v", err)
	}
	if got := r.text(`select payload->>'inverse_of' from action_request where id = $1::uuid`, undoID); got != r.changes {
		t.Fatalf("the undo reverses %s, want %s", got, r.changes)
	}
	inverse := r.text(`select payload->>'changeset_id' from action_request where id = $1::uuid`, undoID)
	if got := r.text(`select coalesce(projected_exposure::text, 'none') from action_changeset where id = $1::uuid`, inverse); got != "none" {
		t.Fatalf("the undo counts %s toward the limits", got)
	}
}

func removalMoves(t *testing.T, operationID string, before, after *jsObj) float64 {
	t.Helper()
	op := magentoPackOperation(t, operationID)
	keyed := changesetKeyedLists(op)
	keyed.clearWith(after, before)
	moved, err := changesetExposure(op, []packs.ChangeRow{{BeforeImage: keyed.baseline(before, after), AfterImage: keyed.settled(before, after)}})
	if err != nil {
		t.Fatal(err)
	}
	return moved
}

func storedProduct(price float64, attributes ...any) *jsObj {
	return jsObjOf("sku", "MARINA-CRN2001", "price", price, "custom_attributes", attributes)
}

func attribute(code string, value any) *jsObj {
	return jsObjOf("attribute_code", code, "value", value)
}

func TestARemovalCountsTheMoveFromTheStoredValueToTheBaseline(t *testing.T) {
	for _, c := range []struct {
		name          string
		operation     string
		before, after *jsObj
		want          float64
	}{
		{"a special price of 7,000 on 7,700", "magentoUpdateProduct",
			storedProduct(7700, attribute("special_price", "7000.000000")),
			jsObjOf("custom_attributes", []any{attribute("special_price", nil)}), 700},
		{"a stored zero on 7,700", "magentoUpdateProduct",
			storedProduct(7700, attribute("special_price", "0.000000")),
			jsObjOf("custom_attributes", []any{attribute("special_price", "")}), 7700},
		{"no special price", "magentoUpdateProduct",
			storedProduct(7700),
			jsObjOf("custom_attributes", []any{attribute("special_price", nil)}), 0},
		{"a special price of 7,000 with a new price of 8,000", "magentoUpdateProduct",
			storedProduct(7700, attribute("special_price", "7000")),
			jsObjOf("price", 8000.0, "custom_attributes", []any{attribute("special_price", nil)}), 1000},
		{"a special price of 7,000 in a bulk change", "magentoBulkUpdateProducts",
			storedProduct(7700, attribute("special_price", "7000")),
			jsObjOf("custom_attributes", []any{attribute("special_price", nil)}), 700},
	} {
		if got := removalMoves(t, c.operation, c.before, c.after); got != c.want {
			t.Errorf("%s: moves %v, want %v", c.name, got, c.want)
		}
	}
}
