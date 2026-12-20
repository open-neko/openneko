package packs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChangesetWritesOnlyToAPISources(t *testing.T) {
	root := filepath.Join(t.TempDir(), "magento")
	if err := os.CopyFS(root, os.DirFS(repoPath("packs", "magento"))); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "actions", "manage_catalog.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(raw), "source: magento_operator", "source: magento_analytics", 1)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadBundle(root); err == nil || !strings.Contains(err.Error(), "which is not an API source") {
		t.Fatalf("a changeset on a database source loaded: %v", err)
	}
}

func TestChangesetSourceSignsInAsTheRuntimeReads(t *testing.T) {
	bearer := "    auth:\n      type: bearer\n      token: \"{{secret.magento.integration_token}}\"\n    read_only: false\n"
	for _, c := range []struct {
		name, auth string
		loads      bool
	}{
		{"an API key in a header", "    auth:\n      type: api_key\n      key_name: x-api-key\n      key_value: \"{{secret.magento.integration_token}}\"\n    read_only: false\n", true},
		{"an API key in the query", "    auth:\n      type: api_key\n      key_name: key\n      key_in: query\n      key_value: \"{{secret.magento.integration_token}}\"\n    read_only: false\n", false},
		{"no sign-in", "    read_only: false\n", false},
		{"an API key with no header name", "    auth:\n      type: api_key\n      key_value: \"{{secret.magento.integration_token}}\"\n    read_only: false\n", false},
	} {
		root := filepath.Join(t.TempDir(), "magento")
		if err := os.CopyFS(root, os.DirFS(repoPath("packs", "magento"))); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(root, "graphjin", "sources.yaml")
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		text := strings.Replace(string(raw), bearer, c.auth, 1)
		if text == string(raw) {
			t.Fatal("the operator source has no bearer sign-in")
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err = LoadBundle(root)
		if c.loads != (err == nil) || !c.loads && !strings.Contains(err.Error(), "does not sign in with a bearer token or an API key in a header") && !strings.Contains(err.Error(), "has no key_name") {
			t.Fatalf("%s: %v", c.name, err)
		}
	}
}

func TestAutomaticChangesNeedDeclaredLimits(t *testing.T) {
	got := EvaluateCaps(&Controls{}, CapsInput{RiskClass: 2, AutoExecution: true})
	if got.Allowed || len(got.Violations) != 1 || got.Violations[0] != "This pack declares no limits for automatic changes" {
		t.Fatalf("got %+v", got)
	}
}

func TestReceiptQueryReadsOnlyPackTables(t *testing.T) {
	for _, c := range []struct{ query, want string }{
		{`mutation M { magentoCreateProduct(body: {}) { id } }`, "one read query"},
		{`query R { users { id email } }`, "the query reads users, which no database source of the pack allows"},
		{`query R { indexer_state { ... on indexer_state { status } } }`, "no fragments and no directives"},
		{`query R { indexer_state @database(name: "core") { status } }`, "no fragments and no directives"},
		{`query R { indexer_state { status } }`, ""},
	} {
		root := filepath.Join(t.TempDir(), "magento")
		if err := os.CopyFS(root, os.DirFS(repoPath("packs", "magento"))); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(root, "actions", "manage_catalog.yaml")
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		text := strings.Replace(string(raw), `"query MagentoIndexerReceipt { indexer_state { indexer_id status updated } }"`, "'"+c.query+"'", 1)
		if text == string(raw) {
			t.Fatal("the receipt query is not in the action")
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err = LoadBundle(root)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: %v", c.query, err)
		}
	}
}

func TestPackCannotDeclareCoreActionKind(t *testing.T) {
	root := filepath.Join(t.TempDir(), "magento")
	if err := os.CopyFS(root, os.DirFS(repoPath("packs", "magento"))); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "actions", "manage_catalog.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(raw), "kind: magento.manage_catalog", "kind: user_admin", 1)
	if text == string(raw) {
		t.Fatal("the action kind is not in the file")
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadBundle(root); err == nil || !strings.Contains(err.Error(), "which OpenNeko keeps for its own actions") {
		t.Fatalf("a pack took a core action kind: %v", err)
	}
}

func TestPercentCeilingHasAFloor(t *testing.T) {
	controls := &Controls{Caps: []Cap{{Key: "maxDiscountPercent", Default: 99}},
		CapRules: []CapRule{{Kind: "ceiling", Cap: "maxDiscountPercent", Fields: []string{"discount_amount"}, Message: "over {cap}%"}}}
	percent := func(row ChangeRow) []string {
		if m, _ := row.AfterImage.(map[string]any); m["simple_action"] == "by_percent" {
			return []string{"discount_amount"}
		}
		return nil
	}
	got := EvaluateCaps(controls, CapsInput{RiskClass: 2, PercentFields: percent,
		Rows: []ChangeRow{{AfterImage: map[string]any{"discount_amount": 95.0, "simple_action": "by_percent"}}}})
	if got.Allowed || got.RiskClass != 0 || len(got.Violations) != 1 || got.Violations[0] != percentFloor.Message {
		t.Fatalf("got %+v", got)
	}
	got = EvaluateCaps(controls, CapsInput{RiskClass: 2, PercentFields: percent,
		Rows: []ChangeRow{{AfterImage: map[string]any{"discount_amount": 95.0, "simple_action": "by_fixed"}}}})
	if !got.Allowed {
		t.Fatalf("a money discount of 95 met the percent floor: %+v", got)
	}
	tier := &Controls{Caps: []Cap{{Key: "maxTiers", Default: 10}}, CapRules: []CapRule{{Kind: "rows", Cap: "maxTiers"}}}
	got = EvaluateCaps(tier, CapsInput{RiskClass: 2, PercentFields: func(ChangeRow) []string { return []string{"price"} },
		Rows: []ChangeRow{{AfterImage: map[string]any{"prices": []any{map[string]any{"price": 92.0}}}}}})
	if got.Allowed || got.Violations[0] != percentFloor.Message {
		t.Fatalf("a percent field with no ceiling rule passed 90: %+v", got)
	}

	root := filepath.Join(t.TempDir(), "magento")
	if err := os.CopyFS(root, os.DirFS(repoPath("packs", "magento"))); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "controls.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(raw), "    block: {atLeast: 90, message: 'A promotion that can create a free or near-free cart is not executable'}\n", "", 1)
	if text == string(raw) {
		t.Fatal("the discount block is not in the controls")
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadBundle(root); err == nil || !strings.Contains(err.Error(), "caps the percent field discount_amount and needs a block at 90 or less") {
		t.Fatalf("a percent ceiling with no block loaded: %v", err)
	}
}

func TestPercentCeilingCheckFollowsTheFieldUnit(t *testing.T) {
	action := func(unit map[string]any) []Artifact {
		return []Artifact{{Kind: KindAction, Content: map[string]any{"domain": "rates", "adapter": map[string]any{
			"operations": map[string]any{"rate_update": map[string]any{"units": map[string]any{"Rate": unit}}}}}}}
	}
	for _, c := range []struct {
		name, cap string
		unit      map[string]any
		fails     bool
	}{
		{"a money field under a Percent cap", "maxRatePercent", map[string]any{"unit": "money"}, false},
		{"a percent field under another cap", "maxRate", map[string]any{"unit": "percent"}, true},
		{"a field that unitBy makes percent", "maxRate", map[string]any{"unit": "money", "unitBy": map[string]any{"field": "kind", "values": map[string]any{"share": "percent"}}}, true},
	} {
		root, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		controls := "caps:\n  - {key: " + c.cap + ", default: 50}\ncapRules:\n  - {kind: ceiling, cap: " + c.cap + ", domains: [rates], fields: [rate], message: over}\n"
		if err := os.WriteFile(filepath.Join(root, "controls.yaml"), []byte(controls), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err = loadControls(root, "controls.yaml", &Manifest{}, action(c.unit))
		if c.fails != (err != nil && strings.Contains(err.Error(), "caps the percent field rate")) {
			t.Fatalf("%s: %v", c.name, err)
		}
	}
}

func TestMoneyFieldNamesADeclaredCurrencyInput(t *testing.T) {
	for _, c := range []struct{ from, to, want string }{
		{"currencyInput: magento.base_currency }", "currencyInput: magento.currency }", "units.price.currencyInput must name a declared input"},
		{"price: { unit: money,", "price: { unit: euro,", ".units.price.unit: expected one of money, percent, count"},
		{"special_to_date: { unit: date }", "special_to_date: { unit: date, currencyInput: magento.base_currency }", "units.special_to_date: a date unit takes no other setting"},
		{"      units: *tierPrice\n      bodyFields: *prices\n", "      units: *tierPrice\n", "operations.tier_prices_delete moves money, so it must list its bodyFields"},
		{"              codes: [price, special_price, cost, msrp]\n", "", "give key and codes together"},
		{"              key: attribute_code\n              codes: [price, special_price, cost, msrp]\n", "", "labels, none, clear and baselines need a key"},
		{"baselines: { special_price: price }", "baselines: { special_price: weight }", "baselines.special_price must pair a listed code with another money field or code"},
		{"baselines: { special_price: price }", "baselines: { gift_wrap: price }", "baselines.gift_wrap must pair a listed code with another money field or code"},
		{"with: { special_price: [", "with: { news_from_date: [", "with.news_from_date needs key, clear and a listed code"},
		{"              clear: \"null\"\n", "", "with.special_price needs key, clear and a listed code"},
		{"noMoney: &productNoMoney [extension_attributes.stock_item,", "noMoney: &productNoMoney [price, extension_attributes.stock_item,", "the field price is in units and in noMoney"},
		{"fieldLabels: &productFieldLabels {", "fieldLabels: &productFieldLabels {weight: weight, ", "fieldLabels.weight must name a field in noMoney"},
		{"noMoney: &productNoMoney [extension_attributes.stock_item,", "noMoney: &productNoMoney [extension_attributes.price, extension_attributes.stock_item,", "the field extension_attributes.price is in units and in noMoney"},
	} {
		root := filepath.Join(t.TempDir(), "magento")
		if err := os.CopyFS(root, os.DirFS(repoPath("packs", "magento"))); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(root, "actions", "manage_catalog.yaml")
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		text := strings.Replace(string(raw), c.from, c.to, 1)
		if text == string(raw) {
			t.Fatalf("the action lacks %q", c.from)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadBundle(root); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: %v", c.to, err)
		}
	}
}

func TestChangeActionErrorNamesTheRealField(t *testing.T) {
	if _, err := LoadBundle(repoPath("packs", "magento")); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ from, to, want string }{
		{"      recordLabel: base price\n", "", "invalid action artifact actions/manage_catalog.yaml: The change operation 'base_prices_set' needs a record label."},
		{"      defaultClass: 1\n      entityType: product\n      recordLabel: base price\n", "      defaultClass: 3\n      entityType: product\n      recordLabel: base price\n",
			"adapter.operations.base_prices_set.defaultClass: expected 1 or 2"},
		{"  kind: changeset\n", "  kind: change_set\n", "adapter.kind: expected one of changeset, changeset_undo, graphjin_api_operation, handoff"},
	} {
		root := filepath.Join(t.TempDir(), "magento")
		if err := os.CopyFS(root, os.DirFS(repoPath("packs", "magento"))); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(root, "actions", "manage_catalog.yaml")
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		text := strings.Replace(string(raw), c.from, c.to, 1)
		if text == string(raw) {
			t.Fatalf("the action lacks %q", c.from)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err = LoadBundle(root)
		if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "union") {
			t.Fatalf("%q: %v", c.to, err)
		}
	}
}

func TestPercentCeilingNameRules(t *testing.T) {
	action := []Artifact{{Kind: KindAction, Content: map[string]any{"domain": "rates", "adapter": map[string]any{
		"operations": map[string]any{"rate_update": map[string]any{"units": map[string]any{"price": map[string]any{"unit": "money"}}}}}}}}
	for _, c := range []struct{ name, cap, field, block, want string }{
		{"a Percent cap with no block", "maxRatePercent", "price", "", "caps a percent and needs a block at 90 or less"},
		{"a discount field with no unit", "maxCut", "discount_value", ", block: {atLeast: 90, message: stop}", "looks like a percent or a discount"},
		{"a pct field with no unit", "maxCut", "rate_pct", "", "looks like a percent or a discount"},
		{"a money field with a unit", "maxCut", "price", "", ""},
		{"a Percent cap with a block", "maxRatePercent", "price", ", block: {atLeast: 90, message: stop}", ""},
	} {
		root, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		controls := "caps:\n  - {key: " + c.cap + ", default: 50}\ncapRules:\n  - {kind: ceiling, cap: " + c.cap + ", domains: [rates], fields: [" + c.field + "], message: over" + c.block + "}\n"
		if err := os.WriteFile(filepath.Join(root, "controls.yaml"), []byte(controls), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err = loadControls(root, "controls.yaml", &Manifest{}, action)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

func TestDailyExposureLimitAddsUpTheDay(t *testing.T) {
	declared := &Controls{
		Caps:     []Cap{{Key: "maxExposure", Default: 100}, {Key: "maxDaily", Default: 250}},
		CapRules: []CapRule{{Kind: "exposure", Cap: "maxExposure"}, {Kind: "daily_exposure", Cap: "maxDaily"}},
	}
	core := &Controls{Caps: []Cap{{Key: "maxExposure", Default: 100}}, CapRules: []CapRule{{Kind: "exposure", Cap: "maxExposure"}}}
	for _, c := range []struct {
		name     string
		controls *Controls
		limit    float64
	}{{"declared", declared, 250}, {"core default", core, 300}} {
		today, passed := 0.0, 0
		for range 10 {
			moved := 99.0
			got := EvaluateCaps(c.controls, CapsInput{RiskClass: 2, ProjectedExposure: &moved, ExposureToday: &today})
			if !got.Allowed {
				if !strings.Contains(strings.Join(got.Violations, " "), "The changes of one day may move") {
					t.Fatalf("%s: %v", c.name, got.Violations)
				}
				break
			}
			today += moved
			passed++
		}
		if want := int(c.limit / 99); passed != want {
			t.Errorf("%s: %d changes of 99 passed, want %d", c.name, passed, want)
		}
	}
}

func TestPriceDeltaPairsEachPriceWithItsOwnStoredValue(t *testing.T) {
	controls := &Controls{
		AttributePairs: &AttributePairs{Name: "attribute_code", Value: "value"},
		Caps:           []Cap{{Key: "maxPriceDeltaPercent", Default: 10}},
		CapRules:       []CapRule{{Kind: "delta", Cap: "maxPriceDeltaPercent", Fields: []string{"price", "special_price", "value"}, Message: "Price delta {delta}% exceeds {cap}%"}},
	}
	before := map[string]any{"sku": "MARINA-CRN2001", "price": 7700.0,
		"custom_attributes": []any{
			map[string]any{"attribute_code": "tax_class_id", "value": "2"},
			map[string]any{"attribute_code": "special_price", "value": "7200.000000"},
		},
		"tier_prices": []any{map[string]any{"customer_group_id": 0.0, "qty": 5.0, "value": 7400.0}},
	}
	small := map[string]any{"sku": "MARINA-CRN2001", "price": 7500.0,
		"custom_attributes": []any{map[string]any{"attribute_code": "special_price", "value": "7000"}},
		"tier_prices":       []any{map[string]any{"customer_group_id": 0.0, "qty": 5.0, "value": 7300.0}},
	}
	if got := EvaluateCaps(controls, CapsInput{RiskClass: 2, Rows: []ChangeRow{{BeforeImage: before, AfterImage: small}}}); got.RiskClass != 2 || len(got.Escalations) != 0 {
		t.Fatalf("small price changes escalated: %+v", got)
	}
	big := map[string]any{"custom_attributes": []any{map[string]any{"attribute_code": "special_price", "value": "3600"}}}
	if got := EvaluateCaps(controls, CapsInput{RiskClass: 2, Rows: []ChangeRow{{BeforeImage: before, AfterImage: big}}}); got.RiskClass != 1 || len(got.Escalations) != 1 || got.Escalations[0] != "Price delta 50.00% exceeds 10%" {
		t.Fatalf("a special price cut by half: %+v", got)
	}
}
