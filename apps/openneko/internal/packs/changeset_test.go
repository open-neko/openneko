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
	if _, err := LoadBundle(root); err == nil || !strings.Contains(err.Error(), "caps a percent and needs a block at 90 or less") {
		t.Fatalf("a percent ceiling with no block loaded: %v", err)
	}
}

func TestMoneyFieldNamesADeclaredCurrencyInput(t *testing.T) {
	for _, c := range []struct{ from, to, want string }{
		{"currencyInput: magento.base_currency }", "currencyInput: magento.currency }", "units.price.currencyInput must name a declared input"},
		{"price: { unit: money,", "price: { unit: euro,", "no union member matched"},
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

func TestEachChangeOperationNamesItsRecord(t *testing.T) {
	if _, err := LoadBundle(repoPath("packs", "magento")); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "magento")
	if err := os.CopyFS(root, os.DirFS(repoPath("packs", "magento"))); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "actions", "manage_catalog.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(raw), "      recordLabel: base price\n", "", 1)
	if text == string(raw) {
		t.Fatal("the base price operation has no record label")
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadBundle(root); err == nil || !strings.Contains(err.Error(), "actions/manage_catalog.yaml") {
		t.Fatalf("an operation with no record label loaded: %v", err)
	}
}
