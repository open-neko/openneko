package webfront

import (
	"context"
	"fmt"
	"slices"
	"strconv"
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

func TestSameDecimalReadsNumbersAsNumbers(t *testing.T) {
	for _, c := range []struct {
		a, b  any
		money bool
		want  bool
	}{
		{"7000.000000", "7000", true, true},
		{"7000.000000", 7000.0, true, true},
		{"7000.50", "7000.5", false, true},
		{"7000.000000", "7000", false, true},
		{"00123", "123", false, false},
		{"7000.01", "7000", true, false},
		{"2026-12-20", "2026-12-20 00:00:00", false, false},
	} {
		if got := sameDecimal(c.a, c.b, c.money); got != c.want {
			t.Errorf("sameDecimal(%v, %v, %v) = %v", c.a, c.b, c.money, got)
		}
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
