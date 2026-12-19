package webfront

import (
	"strings"
	"testing"

	"github.com/open-neko/neko/apps/openneko/internal/packs"
)

func TestChangesetExposureComesFromTheMoneyFields(t *testing.T) {
	op := &changesetOperation{Units: map[string]changesetUnit{
		"price": {Unit: "money"},
		"qty":   {Unit: "count"},
		"discount_amount": {Unit: "money", UnitBy: &struct {
			Field  string            `json:"field"`
			Values map[string]string `json:"values"`
		}{Field: "simple_action", Values: map[string]string{"by_percent": "percent"}}},
	}}
	value := func(raw string) any {
		v, err := jsParse([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	rows := []packs.ChangeRow{
		{BeforeImage: value(`{"product":{"price":100,"qty":5}}`), AfterImage: value(`{"product":{"price":130,"qty":500}}`)},
		{BeforeImage: value(`{}`), AfterImage: value(`{"rule":{"simple_action":"by_fixed","discount_amount":"20"}}`)},
		{BeforeImage: value(`{}`), AfterImage: value(`{"rule":{"simple_action":"by_percent","discount_amount":95}}`)},
		{BeforeImage: value(`{"product":{"price":40}}`), AfterImage: value(`{"product":{"name":"Mug"}}`)},
	}
	if got, err := changesetExposure(op, rows); err != nil || got != 50 {
		t.Fatalf("exposure %v %v, want 50", got, err)
	}
	if got, err := changesetExposure(op, nil); err != nil || got != 0 {
		t.Fatalf("no rows: %v %v", got, err)
	}
}

func TestChangesetExposureCountsDeletesSwapsAndRefusesOddNumbers(t *testing.T) {
	value := func(raw string) any {
		v, err := jsParse([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	units := map[string]changesetUnit{"price": {Unit: "money"}}
	update := &changesetOperation{Units: units, EntityIDField: "sku"}
	remove := &changesetOperation{Units: units, Effect: "delete", EntityIDField: "sku"}
	cases := []struct {
		name          string
		op            *changesetOperation
		before, after string
		want          float64
	}{
		{"delete reads the record", remove, `{"sku":"A","price":250}`, `{}`, 250},
		{"delete names the prices", remove, `{}`, `{"prices":[{"sku":"A","price":10},{"sku":"A","price":-40}]}`, 50},
		{"swap by position", update, `{"tier":[{"sku":"A","price":10},{"sku":"A","price":1000}]}`, `{"tier":[{"sku":"A","price":1000},{"sku":"A","price":10}]}`, 1980},
		{"swap by key", update, `{"items":[{"sku":"A","price":10},{"sku":"B","price":1000}]}`, `{"items":[{"sku":"B","price":10},{"sku":"A","price":1000}]}`, 1980},
		{"item dropped from a list", update, `{"tier":[{"sku":"A","price":10},{"sku":"A","price":30}]}`, `{"tier":[{"sku":"A","price":10}]}`, 30},
		{"field absent from a patch", update, `{"sku":"A","price":40}`, `{"sku":"A","name":"Mug"}`, 0},
	}
	for _, c := range cases {
		rows := []packs.ChangeRow{{BeforeImage: value(c.before), AfterImage: value(c.after)}}
		if got, err := changesetExposure(c.op, rows); err != nil || got != c.want {
			t.Errorf("%s: %v %v, want %v", c.name, got, err, c.want)
		}
	}
	for _, odd := range []string{`" 100"`, `"1,000"`, `"1e3"`, `"12.5.1"`, `"Infinity"`} {
		rows := []packs.ChangeRow{{BeforeImage: value(`{"price":1}`), AfterImage: value(`{"price":` + odd + `}`)}}
		if _, err := changesetExposure(update, rows); err == nil || !strings.Contains(err.Error(), "plain number") {
			t.Errorf("%s: %v", odd, err)
		}
	}
}

func TestChangesetExposureCountsMoneyInKeyedLists(t *testing.T) {
	op := &changesetOperation{EntityIDField: "sku", Units: map[string]changesetUnit{
		"price": {Unit: "money"},
		"value": {Unit: "money", In: []changesetMoneyList{
			{List: "custom_attributes", Key: "attribute_code", Codes: []string{"special_price", "cost"}},
			{List: "tier_prices"},
		}},
	}}
	value := func(raw string) any {
		v, err := jsParse([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	before := value(`{"product":{"sku":"MB01","price":"34.00","custom_attributes":[{"attribute_code":"description","value":"Bag"},{"attribute_code":"special_price","value":"30.00"},{"attribute_code":"cost","value":"12.00"}],"tier_prices":[{"customer_group_id":0,"qty":5,"value":"32.00"}]}}`)
	after := value(`{"product":{"sku":"MB01","custom_attributes":[{"attribute_code":"special_price","value":"1"},{"attribute_code":"description","value":"New text"}],"tier_prices":[{"customer_group_id":0,"qty":5,"value":"2.00"}]}}`)
	moved, err := changesetExposure(op, []packs.ChangeRow{{BeforeImage: before, AfterImage: after}})
	if err != nil {
		t.Fatal(err)
	}
	if moved != 29+30 {
		t.Fatalf("moved %v, want 59: special price 30 to 1 and tier price 32 to 2", moved)
	}
}

func TestChangesetBodyShapeRefusesAnUnlistedField(t *testing.T) {
	op := &changesetOperation{BodyKey: "product", BodyFields: []string{"sku", "price", "custom_attributes"}}
	ok, _ := jsParse([]byte(`{"product":{"sku":"MB01","custom_attributes":[]}}`))
	if err := changesetBodyShape(op, "Shop", ok); err != nil {
		t.Fatal(err)
	}
	bad, _ := jsParse([]byte(`[{"product":{"sku":"MB01","msrp":"1"}}]`))
	err := changesetBodyShape(op, "Shop", bad)
	if err == nil || !strings.Contains(err.Error(), "cannot carry the field msrp") {
		t.Fatalf("got %v", err)
	}
}

func TestChangesetBodyShapeCoversTheWholeBody(t *testing.T) {
	op := &changesetOperation{
		BodyKey:    "product",
		BodyFields: []string{"sku", "extension_attributes.website_ids", "custom_attributes.attribute_code", "custom_attributes.value", "links.sku", "links.value", "group"},
		NoMoney:    []string{"media_gallery_entries"},
		Units: map[string]changesetUnit{"value": {Unit: "money", In: []changesetMoneyList{
			{List: "custom_attributes", Key: "attribute_code", Codes: []string{"special_price"}},
		}}},
	}
	for body, refused := range map[string]string{
		`{"product":{"sku":"MB01","extension_attributes":{"website_ids":[1]},"custom_attributes":[{"attribute_code":"special_price","value":"5"}],"media_gallery_entries":[{"price":1,"x":{"y":2}}]}}`: "",
		`{"product":{"sku":"MB01"},"extra":{"price":9999}}`:                                     "field extra",
		`{"product":{"extension_attributes":{"bundle_product_options":[{"price":9}]}}}`:         "field extension_attributes.bundle_product_options",
		`{"product":{"links":[{"sku":"a","value":"9999"}]}}`:                                    "field links.value",
		`{"product":{"group":{"price":9999}}}`:                                                  "field group",
		`{"product":{"group":[{"price":9999}]}}`:                                                "field group",
		`{"product":{"custom_attributes":[{"attribute_code":"cost","value":"5","extra":"1"}]}}`: "field custom_attributes.extra",
	} {
		v, err := jsParse([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		err = changesetBodyShape(op, "Shop", v)
		if refused == "" && err != nil {
			t.Errorf("%s: %v", body, err)
		}
		if refused != "" && (err == nil || !strings.Contains(err.Error(), "cannot carry the "+refused+".")) {
			t.Errorf("%s: got %v, want the %s refused", body, err, refused)
		}
	}
}
