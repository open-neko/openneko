package packs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMagentoPageLoads(t *testing.T) {
	b, err := LoadBundle(repoPath("packs", "magento"))
	if err != nil {
		t.Fatal(err)
	}
	if b.Page == nil || b.Page.Title != "Store operations" || len(b.Page.Cards) != 2 {
		t.Fatalf("page %+v", b.Page)
	}
	var kinds []string
	for _, card := range b.Page.Cards {
		for _, s := range card.Sections {
			kinds = append(kinds, s.Kind)
		}
	}
	if strings.Join(kinds, ",") != "domainControls,notice,autoRules,activity,checks" {
		t.Errorf("sections %v", kinds)
	}
}

func TestPageRefusesUndeclaredParts(t *testing.T) {
	controls := &Controls{Caps: []Cap{{Key: "maxRows"}}, Domains: []DomainControl{{Domain: "catalog"}}}
	base := "title: Ops\ncards:\n  - title: Card\n    sections:\n"
	for name, c := range map[string]struct {
		section string
		want    string
	}{
		"kind":        {"      - {kind: script, src: x}\n", "must be one of"},
		"field":       {"      - {kind: notice, title: A, text: B, onClick: run}\n", "unrecognized key"},
		"url":         {"      - {kind: notice, title: A, text: 'See https://example.com'}\n", "plain text"},
		"html":        {"      - {kind: notice, title: A, text: '<b>B</b>'}\n", "plain text"},
		"template":    {"      - {kind: notice, title: A, text: '{{secret}}'}\n", "plain text"},
		"cap":         {"      - {kind: domainControls, eligible: a, approvalOnly: b, automatic: c, approval: d, autoLabel: e, caps: [{key: maxRefund, label: R}]}\n", "declared cap"},
		"domain":      {"      - {kind: domainControls, eligible: a, approvalOnly: b, automatic: c, approval: d, autoLabel: e, caps: [{key: maxRows, label: R, domains: [payments]}]}\n", "declared domains"},
		"summary":     {"      - {kind: domainControls, eligible: a, approvalOnly: b, automatic: c, approval: d, autoLabel: e, summary: 'Up to {maxRefund}'}\n", "declared caps"},
		"place":       {"      - {kind: notice, title: A, text: B}\nshortcuts: {title: S, items: [{place: 'https://x', title: T, text: U}]}\n", "expected one of"},
		"no controls": {"      - {kind: autoRules, title: A, unavailable: B}\n", "controls file"},
	} {
		dir, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "page.yaml"), []byte(base+c.section), 0o600); err != nil {
			t.Fatal(err)
		}
		withControls := controls
		if name == "no controls" {
			withControls = nil
		}
		if _, err := loadPage(dir, "page.yaml", withControls); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
