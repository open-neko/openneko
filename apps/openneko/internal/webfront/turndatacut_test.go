package webfront

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func listResult(rows int, extra string) *jsObj {
	items := make([]string, rows)
	for i := range items {
		items[i] = `{"id":1,"lines":[{"id":1},{"id":2}]}`
	}
	text := `{"data":{"orders":[` + strings.Join(items, ",") + `]}` + extra + `}`
	return jsObjOf("content", []any{jsObjOf("type", "text", "text", text)})
}

func TestRefuseCutList(t *testing.T) {
	ctx := context.Background()
	const orders = `,"truncation":{"message":"m","roots":[{"path":"orders","rows":20,"limit":20}]}`
	refused := func(r *jsObj) bool { return jsTruthy(jsGet(r, "isError")) }
	text := func(r *jsObj) string {
		s, _ := jsGet(jsArray(jsGet(r, "content"))[0], "text").(string)
		return s
	}
	check := func(query string, variables any, result *jsObj) *jsObj {
		return refuseCutList(ctx, query, variables, result)
	}

	t.Run("a list with no limit that was cut gives an error and no rows", func(t *testing.T) {
		got := check(`{ orders(where: {vendorid: {eq: 1}}) { id } }`, nil, listResult(20, orders))
		if !refused(got) || !strings.Contains(text(got), "no limit on orders") || strings.Contains(text(got), `"id"`) {
			t.Fatalf("result: %s", text(got))
		}
	})
	t.Run("a list with no limit is refused at 20 rows with no notice", func(t *testing.T) {
		if got := check(`{ orders { id } }`, nil, listResult(20, "")); !refused(got) {
			t.Fatal("the list passed")
		}
		if got := check(`{ orders { id } }`, nil, listResult(19, "")); refused(got) {
			t.Fatalf("a short list was refused: %s", text(got))
		}
	})
	t.Run("a grouped result with no limit passes", func(t *testing.T) {
		if got := check(`{ orders { vendorid count_id } }`, nil, listResult(51, "")); refused(got) {
			t.Fatalf("a grouped result was refused: %s", text(got))
		}
	})
	t.Run("a nested list is refused by its path", func(t *testing.T) {
		got := check(`query { orders(limit: 50, order_by: {id: asc}) { id lines(limit: 2) { id } } }`, nil, listResult(3, ""))
		if !refused(got) || !strings.Contains(text(got), "orders.lines (limit 2)") {
			t.Fatalf("result: %s", text(got))
		}
	})
	t.Run("a list under an alias is known by the alias", func(t *testing.T) {
		if got := check(`{ orders: purchaseorderheader { id } }`, nil, listResult(20, orders)); !refused(got) {
			t.Fatal("the cut list passed")
		}
	})
	t.Run("a list that holds as many rows as its limit is refused", func(t *testing.T) {
		for _, query := range []string{`{ orders(limit: 5, order_by: {id: asc}) { id } }`, `{ orders(first: 5) { id } }`} {
			got := check(query, nil, listResult(5, ""))
			if !refused(got) || !strings.Contains(text(got), "orders (limit 5)") || !strings.Contains(text(got), "page_ok") {
				t.Fatalf("%s: %s", query, text(got))
			}
		}
		got := check(`query($n: Int) { orders(limit: $n) { id } }`, jsObjOf("n", float64(5)), listResult(5, ""))
		if !refused(got) {
			t.Fatal("a limit from a variable passed")
		}
	})
	t.Run("a list that a role cut below the limit of the query is refused", func(t *testing.T) {
		if got := check(`{ orders(limit: 500, order_by: {id: asc}) { id } }`, nil, listResult(20, orders)); !refused(got) {
			t.Fatal("the cut list passed")
		}
	})
	t.Run("a list below its limit passes", func(t *testing.T) {
		if got := check(`{ orders(limit: 500, order_by: {id: asc}) { id } }`, nil, listResult(40, "")); refused(got) {
			t.Fatalf("a complete list was refused: %s", text(got))
		}
	})
	t.Run("a call that takes a page on purpose passes", func(t *testing.T) {
		if got := refuseCutList(allowPage(ctx), `{ orders(limit: 5) { id } }`, nil, listResult(5, orders)); refused(got) {
			t.Fatal("the page was refused")
		}
	})
	t.Run("a page with no limit of its own is refused", func(t *testing.T) {
		got := refuseCutList(allowPage(ctx), `{ orders { id } }`, nil, listResult(20, ""))
		if !refused(got) || !strings.Contains(text(got), "limit of its own") {
			t.Fatalf("the cut list passed as a page: %s", text(got))
		}
		if got := refuseCutList(allowPage(allowCutList(ctx)), `{ orders { id } }`, nil, listResult(20, "")); refused(got) {
			t.Fatal("a stored plan that takes a page was refused")
		}
	})
	t.Run("a query that does not parse is refused when its list was cut", func(t *testing.T) {
		if got := check(`{ orders(limit: 20 { id }`, nil, listResult(20, orders)); !refused(got) {
			t.Fatal("the cut list passed")
		}
	})
	t.Run("a tool with no query is refused on a notice", func(t *testing.T) {
		if got := check("", nil, listResult(20, orders)); !refused(got) {
			t.Fatal("the cut list passed")
		}
	})
	t.Run("a script reads a full page of a list that has a limit", func(t *testing.T) {
		script := allowScriptPages(ctx)
		if got := refuseCutList(script, `{ orders(limit: 20, offset: 40, order_by: { id: asc }) { id } }`, nil, listResult(20, "")); refused(got) {
			t.Fatal("a full page of a script was refused")
		}
		got := refuseCutList(script, `{ orders { id } }`, nil, listResult(20, orders))
		if !refused(got) {
			t.Fatal("a script list with no limit passed")
		}
		if _, err := scriptDataOf(got); err == nil || !strings.Contains(err.Error(), "sets no limit") {
			t.Fatalf("script data: %v", err)
		}
	})
	t.Run("a script gets the error, not the rows", func(t *testing.T) {
		_, err := scriptDataOf(check(`{ orders { id } }`, nil, listResult(20, orders)))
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
