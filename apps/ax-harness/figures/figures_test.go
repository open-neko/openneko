package figures

import (
	"reflect"
	"testing"
)

func TestLedgerNamesTheSourceOfEachFigure(t *testing.T) {
	var l Ledger
	l.Add(SourceData, `{"data":{"orders":[{"count_id":378,"total_cents":1610000,"due":"2026-11-05T00:00:00"}]}}`)
	l.Add(SourcePrompt, "bring the late orders under 280")
	l.AddCode(`const over = rows.count - 279; console.log(over, 4012)`, "99 4012", `{"share":0.132}`)

	got := l.Attribute("378 orders are late as of 2026-11-05, 99 over the goal of 280. That is 13.2% of 2,860, worth $16,100.00. We need 12 more and 4012 in all, top 5.")
	want := []Figure{
		{"378", SourceData}, {"99", SourceCode}, {"280", SourcePrompt}, {"13.2%", SourceCode},
		{"2,860", ""}, {"$16,100.00", SourceData}, {"12", ""}, {"4012", ""},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("figures:\n got %+v\nwant %+v", got, want)
	}
	if u := Unverified(got); !reflect.DeepEqual(u, []string{"2,860", "12", "4012"}) {
		t.Fatalf("unverified: %v", u)
	}
}

func TestTypedFigures(t *testing.T) {
	var l Ledger
	l.Add(SourceData, `{"rows":[{"late":378}]}`)
	l.Add(SourcePrompt, "goal 279")
	code := `final("Late orders", {late: 378, over: 99, goal: 279, share: rows.length / 51})`
	if got := l.Typed(code, `["Late orders",{"late":378,"over":99,"goal":279,"share":0.4}]`); !reflect.DeepEqual(got, []string{"99"}) {
		t.Fatalf("typed: %v", got)
	}
}
