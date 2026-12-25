package webfront

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// fakeCompanyData answers the catalog and the sample queries of the ontology
// checks from a small set of tables.
func fakeCompanyData(t *testing.T) *httptest.Server {
	tables := map[string]map[string][]string{
		"orders":    {"order_id": {"1", "2", "3"}, "customer_id": {"10", "11", "12"}, "supplier_code": {`"A"`, `"B"`, `"Z"`}, "total_due": {"5"}},
		"customers": {"customer_id": {"10", "11", "12", "13"}, "name": {`"Ada"`}},
		"suppliers": {"code": {`"A"`}},
	}
	catalogTable := regexp.MustCompile(`table_name: \{ eq: "(\w+)" \}`)
	sample := regexp.MustCompile(`query \{ (\w+)\(limit: \d+, distinct: \[(\w+)\], where: \{ \w+: \{ (is_null: false|in: \[(.*)\]) \} \}\)`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Query string }
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		rows := []map[string]any{}
		reply := func(key string) { _ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{key: rows}}) }
		switch q := body.Query; {
		case strings.Contains(q, `kind: { eq: "column" }`):
			m := catalogTable.FindStringSubmatch(q)
			var names []string
			for c := range tables[m[1]] {
				names = append(names, c)
			}
			slices.Sort(names)
			for _, c := range names {
				rows = append(rows, map[string]any{"column_name": c})
			}
			reply("gj_catalog")
		case strings.Contains(q, "gj_catalog"):
			rows = append(rows, map[string]any{"table_name": "orders"})
			reply("gj_catalog")
		case strings.Contains(q, "broken"):
			_, _ = w.Write([]byte(`{"errors":[{"message":"table not found: broken"}]}`))
		case sample.MatchString(q):
			m := sample.FindStringSubmatch(q)
			for _, v := range tables[m[1]][m[2]] {
				if m[4] == "" || slices.Contains(strings.Split(m[4], ", "), v) {
					rows = append(rows, map[string]any{m[2]: json.RawMessage(v)})
				}
			}
			reply(m[1])
		default:
			reply("orders")
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestOntologyKeepsWhatTheCompanyMeans(t *testing.T) {
	f, db := signedInChatFront(t)
	a := f.API
	ctx := context.Background()
	srv := fakeCompanyData(t)
	seed(t, db, `insert into data_source (org_id, kind, name, graphql_url, mcp_url, auth_mode, enabled, is_default)
		values ('org', 'graphjin', 'Company data', $1, $1, 'none', true, true)`, srv.URL)

	tool := func(name string) toolDef {
		t.Helper()
		for _, d := range a.ontologyTools("neko_ontology", "org", false) {
			if d.name == name {
				return d
			}
		}
		t.Fatalf("no tool %s", name)
		return toolDef{}
	}
	save := func(pairs ...any) map[string]any {
		t.Helper()
		res, err := tool("save_items").call(ctx, jsObjOf("items", []any{jsObjOf(pairs...)}))
		if err != nil {
			t.Fatal(err)
		}
		var out struct{ Items []map[string]any }
		if err := json.Unmarshal([]byte(res.text), &out); err != nil || len(out.Items) != 1 {
			t.Fatalf("save answer: %s", res.text)
		}
		return out.Items[0]
	}
	search := func(query string) string {
		t.Helper()
		res, err := tool("search").call(ctx, jsObjOf("query", query))
		if err != nil {
			t.Fatal(err)
		}
		return res.text
	}

	t.Run("a table that does not exist is refused", func(t *testing.T) {
		got := save("kind", "concept", "name", "Invoice", "meaning", "A bill to a customer.", "table", "invoices")
		reason, _ := got["reason"].(string)
		if got["saved"] != false || !strings.Contains(reason, `no table "invoices"`) || !strings.Contains(reason, "orders") {
			t.Fatalf("got %v", got)
		}
	})
	t.Run("a column that does not exist is refused with the real columns", func(t *testing.T) {
		got := save("kind", "concept", "name", "Order", "meaning", "A sale to a customer.", "table", "orders",
			"columns", []any{jsObjOf("name", "amount", "meaning", "The order total.")})
		reason, _ := got["reason"].(string)
		if got["saved"] != false || !strings.Contains(reason, `no column "amount"`) || !strings.Contains(reason, "total_due") {
			t.Fatalf("got %v", got)
		}
	})
	t.Run("a concept on real columns is checked", func(t *testing.T) {
		got := save("kind", "concept", "name", "Order", "meaning", "A sale to a customer. One row for each order.", "table", "orders",
			"aliases", []any{"sale", "purchase order"}, "columns", []any{jsObjOf("name", "total_due", "meaning", "The order total with tax.")})
		if got["saved"] != true || got["how_we_know"] != "checked on the data" {
			t.Fatalf("got %v", got)
		}
	})
	t.Run("a relationship with matching values is checked", func(t *testing.T) {
		got := save("kind", "relationship", "name", "Order to customer", "meaning", "Each order belongs to one customer.",
			"from_table", "orders", "from_column", "customer_id", "to_table", "customers", "to_column", "customer_id")
		if got["saved"] != true || got["how_we_know"] != "checked on the data" {
			t.Fatalf("got %v", got)
		}
	})
	t.Run("a relationship whose values do not match is refused", func(t *testing.T) {
		got := save("kind", "relationship", "name", "Order to supplier", "meaning", "Each order has a supplier.",
			"from_table", "orders", "from_column", "supplier_code", "to_table", "suppliers", "to_column", "code")
		reason, _ := got["reason"].(string)
		if got["saved"] != false || !strings.Contains(reason, "of 3 sampled values, 1 exist") {
			t.Fatalf("got %v", got)
		}
	})
	t.Run("a metric with a query that fails is refused", func(t *testing.T) {
		got := save("kind", "metric", "name", "Revenue", "meaning", "Money from orders.", "calculation", "Sum of total_due.",
			"query", "query { broken { id } }")
		if got["saved"] != false || !strings.Contains(got["reason"].(string), "table not found") {
			t.Fatalf("got %v", got)
		}
		if got := save("kind", "metric", "name", "Revenue", "meaning", "Money from orders.", "calculation", "Sum of total_due.",
			"query", "mutation { orders(delete: true) { id } }"); got["saved"] != false {
			t.Fatalf("a mutation was saved: %v", got)
		}
	})
	t.Run("a metric is a guess until a query runs", func(t *testing.T) {
		got := save("kind", "metric", "name", "Revenue", "meaning", "Money from orders.", "calculation", "Sum of total_due of all orders.", "table", "orders")
		if got["saved"] != true || got["how_we_know"] != "a guess" {
			t.Fatalf("got %v", got)
		}
		got = save("kind", "metric", "name", "Revenue", "query", "query { orders { total_due } }")
		if got["saved"] != true || got["how_we_know"] != "checked on the data" {
			t.Fatalf("got %v", got)
		}
	})
	t.Run("a later run finds the item by another name, with its relationships", func(t *testing.T) {
		got := search("how many sales last month")
		for _, want := range []string{`"name":"Order"`, `"table":"orders"`, "The order total with tax.", `"name":"Order to customer"`} {
			if !strings.Contains(got, want) {
				t.Fatalf("search lacks %s: %s", want, got)
			}
		}
		if got := search("revenue"); !strings.Contains(got, "Sum of total_due of all orders.") || !strings.Contains(got, "query { orders") {
			t.Fatalf("the correction lost a field: %s", got)
		}
	})
	t.Run("a correction from a person keeps the other fields", func(t *testing.T) {
		got := save("kind", "concept", "name", "order", "meaning", "A confirmed sale. Quotes are not orders.", "source", "person")
		if got["saved"] != true || got["how_we_know"] != "said by a person" {
			t.Fatalf("got %v", got)
		}
		found := search("order")
		for _, want := range []string{"Quotes are not orders.", `"table":"orders"`, "The order total with tax.", `"aliases":["sale","purchase order"]`} {
			if !strings.Contains(found, want) {
				t.Fatalf("search lacks %s: %s", want, found)
			}
		}
		var n int
		if err := db.QueryRow(ctx, `select count(*) from ontology_item where org_id = 'org' and kind = 'concept'`).Scan(&n); err != nil || n != 1 {
			t.Fatalf("concepts = %d %v", n, err)
		}
	})
	t.Run("a run starts with the whole of a small ontology", func(t *testing.T) {
		text, err := a.ontologyForRequest(ctx, "org", "Which customer had the most sales last year?")
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"This is the whole ontology.", "- [concept] Order (also: sale, purchase order), table orders.",
			"total_due = The order total with tax.", "- [relationship] Order to customer: orders.customer_id -> customers.customer_id.",
			"(said by a person)", "- [metric] Revenue"} {
			if !strings.Contains(text, want) {
				t.Fatalf("the start text lacks %q: %s", want, text)
			}
		}
	})
	t.Run("the overview stays within its size and the switch turns it off", func(t *testing.T) {
		save("kind", "company", "name", "x", "meaning", "The company sells bicycles to stores.")
		for i := range 200 {
			seed(t, db, `insert into ontology_item (org_id, kind, name, meaning) values ('org', 'concept', $1, $2)`,
				"Concept "+string(rune('a'+i%26))+strings.Repeat("x", i), strings.Repeat("Long meaning. ", 20))
		}
		text, err := a.ontologyOverview(ctx, "org")
		if err != nil {
			t.Fatal(err)
		}
		if n := len([]rune(text)); n > ontologyOverviewMaxRunes+60 || !strings.HasPrefix(text, "The company sells bicycles to stores.") ||
			!strings.Contains(text, "The search gives the other items.") {
			t.Fatalf("overview has %d runes: %.200s", n, text)
		}
		start, err := a.ontologyForRequest(ctx, "org", "Which customer had the most sales last year?")
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"The items that fit this request, in full:", "- [concept] Order (also: sale, purchase order), table orders.",
			"- [relationship] Order to customer"} {
			if !strings.Contains(start, want) {
				t.Fatalf("the start text of a large ontology lacks %q: %.400s", want, start)
			}
		}
		if strings.Contains(start, "This is the whole ontology.") || strings.Contains(start, "[metric] Revenue") {
			t.Fatalf("a large ontology went in whole: %.300s", start)
		}
		if err := a.setOntology(ctx, "org", false); err != nil {
			t.Fatal(err)
		}
		if text, err := a.ontologyOverview(ctx, "org"); err != nil || text != "" {
			t.Fatalf("overview with the switch off: %q %v", text, err)
		}
	})
}

func TestOntologyInPrompts(t *testing.T) {
	work := buildWorkPrompt(workPromptInput{Backend: "ax", Ontology: "Concepts:\n- Order (orders): A sale."})
	for _, want := range []string{"<ontology>", "- Order (orders): A sale.", "mcp_neko_ontology_search", "mcp_neko_ontology_save_items"} {
		if !strings.Contains(work, want) {
			t.Fatalf("work prompt lacks %s", want)
		}
	}
	if strings.Contains(buildWorkPrompt(workPromptInput{Backend: "ax"}), "<ontology>") {
		t.Fatal("a work prompt with no overview holds the ontology section")
	}
	flow := buildWorkflowPrompt(workflowPromptInput{Backend: "ax", Name: "Check", Ontology: "Concepts:\n- Order (orders): A sale."})
	if !strings.Contains(flow, "mcp_neko_ontology_search") || strings.Contains(flow, "save_items") {
		t.Fatal("a workflow prompt reads the ontology and has no rule about saves")
	}
	bot := buildBotPrompt(botPromptInput{Bot: threadBot{Name: "Mochi"}, Person: "Ada", Ontology: "Concepts:\n- Order (orders): A sale."})
	if !strings.Contains(bot, "mcp_neko_bot_search_ontology") || !strings.Contains(bot, "When Ada tells you") {
		t.Fatal("bot prompt lacks the ontology section")
	}
}

func TestOntologyRanking(t *testing.T) {
	items := []ontologyItem{
		{Kind: "concept", Name: "Sales order", Aliases: []string{"sale"}, Meaning: "One order of a customer.", Detail: map[string]any{"table": "sales_order_header"}},
		{Kind: "concept", Name: "Purchase order", Meaning: "One order to a vendor.", Detail: map[string]any{"table": "purchase_order_header"}},
		{Kind: "concept", Name: "Territory", Meaning: "A sales region.", Detail: map[string]any{"table": "sales_territory", "columns": map[string]any{"name": "The name of the region."}}},
		{Kind: "concept", Name: "Employee", Meaning: "A person who works here.", Detail: map[string]any{"table": "employee"}},
	}
	names := func(found []ontologyItem) string {
		var out []string
		for _, it := range found {
			out = append(out, it.Name)
		}
		return strings.Join(out, ", ")
	}
	if got := names(rankOntology(items, "Which territories had the most sales?", false)); !strings.HasPrefix(got, "Territory, Sales order") {
		t.Fatalf("a name and a rare word did not come first: %s", got)
	}
	if got := names(rankOntology(items, "How many vendors did we pay?", false)); got != "Purchase order" {
		t.Fatalf("one word in one item gave %q", got)
	}
	if got := rankOntology(items, "What is the weather in Dubai?", false); got != nil {
		t.Fatalf("a request with no shared word gave %s", names(got))
	}
	same := []ontologyItem{{Kind: "concept", Name: "Order A", Meaning: "An order."}, {Kind: "concept", Name: "Order B", Meaning: "An order."}}
	if got := rankOntology(same, "orders", false); got != nil {
		t.Fatalf("words that do not tell the items apart gave %s", names(got))
	}
	if got := rankOntology(same, "orders", true); len(got) != 2 {
		t.Fatalf("a direct search gave %d items, want 2", len(got))
	}
}
