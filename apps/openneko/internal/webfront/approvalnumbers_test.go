package webfront

import "testing"

func TestAgentNumbersMatchTheOrder(t *testing.T) {
	body, _ := jsParse([]byte(`{"call":{"body":{"vendor_id":1676,"ship_method_id":5,"items":[
		{"product_id":858,"quantity":500,"unit_price":9.15},
		{"product_id":859,"quantity":500,"unit_price":9.15},
		{"product_id":860,"quantity":500,"unit_price":9.15}]}}}`))
	match := []string{
		"Order 1,500 Half-Finger Gloves (S, M, L) from Team Athletic Co. for $13,725.",
		"Half-Finger Gloves (S: 500, M: 500, L: 500)",
		"$13,725.00",
		"About 15 days, by Cargo Transport 5",
		"Due on July 25, 2025",
		"Hitch Rack - 4-Bike",
	}
	if n, bad := unmatchedAgentNumber(body, match); bad {
		t.Errorf("a matching text gave %q", n)
	}
	if _, bad := unmatchedAgentNumber(body, []string{"Team Athletic Co.", "Half-Finger Gloves"}); bad {
		t.Error("a text with no numbers was refused")
	}
	for _, text := range []string{"Order 1,500 gloves for $1,372.50.", "Order 1,600 gloves.", "Total: $13,725.01"} {
		if _, bad := unmatchedAgentNumber(body, []string{text}); !bad {
			t.Errorf("%q passed", text)
		}
	}
}

func TestCalmCapsWritesShoutedWordsInNormalCase(t *testing.T) {
	if got := calmCaps("15 days lead time (CARGO TRANSPORT 5), SKU BC-M005, USD"); got != "15 days lead time (Cargo Transport 5), SKU BC-M005, USD" {
		t.Errorf("got %q", got)
	}
}
