package webfront

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func cutResult(roots string) *jsObj {
	text := `{"data":{"orders":[{"id":1}]}` + roots + `}`
	return jsObjOf("content", []any{jsObjOf("type", "text", "text", text)})
}

func TestRefuseCutList(t *testing.T) {
	ctx := context.Background()
	const orders = `,"truncation":{"message":"m","roots":[{"path":"orders","rows":20,"limit":20}]}`
	const lines = `,"truncation":{"message":"m","roots":[{"path":"orders.lines","rows":20,"limit":20}]}`
	refused := func(r *jsObj) bool { return jsTruthy(jsGet(r, "isError")) }
	text := func(r *jsObj) string {
		s, _ := jsGet(jsArray(jsGet(r, "content"))[0], "text").(string)
		return s
	}

	t.Run("a list with no limit that was cut gives an error and no rows", func(t *testing.T) {
		got := refuseCutList(ctx, `{ orders(where: {vendorid: {eq: 1}}) { id } }`, cutResult(orders))
		if !refused(got) || !strings.Contains(text(got), "list orders") || strings.Contains(text(got), `"id"`) {
			t.Fatalf("result: %s", text(got))
		}
	})
	t.Run("a nested list with no limit is refused by its path", func(t *testing.T) {
		got := refuseCutList(ctx, `query { orders(limit: 50, order_by: {id: asc}) { id lines { id } } }`, cutResult(lines))
		if !refused(got) || !strings.Contains(text(got), "orders.lines") {
			t.Fatalf("result: %s", text(got))
		}
	})
	t.Run("a list under an alias is known by the alias", func(t *testing.T) {
		if got := refuseCutList(ctx, `{ orders: purchaseorderheader { id } }`, cutResult(orders)); !refused(got) {
			t.Fatal("the cut list passed")
		}
	})
	t.Run("a list with its own limit passes with its notice", func(t *testing.T) {
		for _, query := range []string{`{ orders(limit: 20) { id } }`, `query($n: Int) { orders(limit: $n) { id } }`, `{ orders(first: 20) { id } }`} {
			got := refuseCutList(ctx, query, cutResult(orders))
			if refused(got) || !strings.Contains(text(got), "truncation") {
				t.Fatalf("%s: %s", query, text(got))
			}
		}
	})
	t.Run("a complete result passes", func(t *testing.T) {
		if got := refuseCutList(ctx, `{ orders { id } }`, cutResult("")); refused(got) {
			t.Fatal("a complete list was refused")
		}
	})
	t.Run("a call that takes a page on purpose passes", func(t *testing.T) {
		if got := refuseCutList(allowCutList(ctx), `{ orders { id } }`, cutResult(orders)); refused(got) {
			t.Fatal("the page was refused")
		}
	})
	t.Run("a query that does not parse is refused when its list was cut", func(t *testing.T) {
		if got := refuseCutList(ctx, `{ orders(limit: 20 { id }`, cutResult(orders)); !refused(got) {
			t.Fatal("the cut list passed")
		}
	})
	t.Run("a script gets the error, not the rows", func(t *testing.T) {
		_, err := scriptDataOf(refuseCutList(ctx, `{ orders { id } }`, cutResult(orders)))
		if err == nil || !strings.Contains(err.Error(), "sets no limit") {
			t.Fatalf("script data: %v", err)
		}
	})
}

// TestDataEngineCallersAreKnown fails when a new file calls DeepORG for
// rows. A new caller must go through callGraphjinTool, which refuses a cut
// list, or carry a check of its own and join this list with its reason.
func TestDataEngineCallersAreKnown(t *testing.T) {
	known := map[string]string{
		"turndata.go":              "callGraphjinTool refuses a cut list",
		"cronsweep.go":             "a watcher refuses a cut list with storedQueryCut",
		"metricrefresh.go":         "a metric card refuses a cut list with storedQueryCut",
		"graphjinapimutation.go":   "sends an approved change and reads the text of a saved query",
		"releasecheck.go":          "checks that a query runs, and takes no figure",
		"packdoctor.go":            "checks that the queries of a pack run, and takes no figure",
		"packprobes.go":            "checks that a list exists, and takes no figure",
		"subscriptions.go":         "sets limit and order_by in each query that it builds",
		"adminitems.go":            "reads the catalog in pages with limit, offset and order_by",
		"adminsources.go":          "reads the catalog for an admin page",
		"packgraphjinwrite.go":     "reads the catalog in pages and writes the config of a pack",
		"packplan.go":              "reads the config and the catalog for the install of a pack",
		"packreview.go":            "reads the config and the catalog for the review of a pack",
		"sourceconfigchange.go":    "reads the catalog for a config change",
		"turnsourceconfigstore.go": "reads and writes the config of a source",
		"packactionruntime.go":     "sends the approved action of a pack",
		"changesetruntime.go":      "sends an approved change and reads its receipt",
	}
	calls := regexp.MustCompile(`\b(callGraphjinMCPTool|graphjinMCPRequest|watcherGraphQL|packServiceQuery|graphjinQuery|gjPost|gjPostVars|catalogPage|packGraphjinQuery|packActionGraphjinQuery)\(`)
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if calls.Match(raw) && known[file] == "" {
			t.Errorf("%s calls DeepORG outside callGraphjinTool", file)
		}
	}
}
