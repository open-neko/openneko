package webfront

import (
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
	if got := changesetExposure(op, rows); got != 50 {
		t.Fatalf("exposure %v, want 50", got)
	}
	if got := changesetExposure(op, nil); got != 0 {
		t.Fatalf("no rows: %v", got)
	}
}
