package webfront

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func mustPlan(t *testing.T, text string) gatherPlan {
	t.Helper()
	v, err := jsParse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := parseGatherPlan(v)
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func TestGatherPlanRefusesWhatItCannotRun(t *testing.T) {
	q := `{"query":"{ orders { id } }"}`
	cases := map[string]string{
		`{"calls":[]}`: "no calls",
		`{"calls":[{"id":"Bad","tool":"mcp_neko_graphjin_execute_graphql","input":` + q + `}]}`:                                                           "id must be",
		`{"calls":[{"id":"now","tool":"mcp_neko_graphjin_execute_graphql","input":` + q + `}]}`:                                                           "used already",
		`{"calls":[{"id":"a","tool":"terminal","input":{"command":"ls"}}]}`:                                                                               "cannot call",
		`{"calls":[{"id":"a","tool":"mcp_neko_workflow_output_emit","input":{}}]}`:                                                                        "cannot call",
		`{"calls":[{"id":"a","tool":"mcp_neko_graphjin_execute_graphql","input":{"query":"mutation { orders(delete:true){id} }"}}]}`:                      "read query",
		`{"calls":[{"id":"a","tool":"mcp_neko_graphjin_execute_graphql","input":{"query":"{ o(where:{d:{gte:\"${later.data.x}\"}}){id} }"}}]}`:            "not now, input or an earlier call",
		`{"calls":[{"id":"a","tool":"mcp_neko_graphjin_execute_graphql","input":{"query":"{ o(where:{d:{gte:\"${now | shout}\"}}){id} }"}}]}`:             "unknown filter",
		`{"calls":[{"id":"a","tool":"web_fetch","input":{"url":"https://x.test"}},{"id":"a","tool":"web_fetch","input":{"url":"https://y.test"}}]}`:       "used already",
		`{"calls":[` + strings.TrimSuffix(strings.Repeat(`{"id":"a","tool":"web_fetch","input":{}},`, gatherMaxCalls+1), ",") + `]}`:                      "the limit is",
		`{"calls":[{"id":"a","tool":"mcp_neko_graphjin_execute_graphql","input":{"query":"  "}}]}`:                                                        "query is empty",
		`{"calls":[{"id":"a","tool":"mcp_neko_graphjin_execute_graphql","input":{"query":"subscription { orders { id } }"}}]}`:                            "read query",
		`{"calls":[{"id":"a","tool":"mcp_neko_graphjin_execute_graphql","input":{"query":"{ o { id } }","variables":{"ids":"${a.data.o | pluck:id}"}}}]}`: "not now, input or an earlier call",
	}
	for text, want := range cases {
		v, err := jsParse([]byte(text))
		if err != nil {
			t.Fatalf("%s: %v", text, err)
		}
		if _, err := parseGatherPlan(v); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s\n got %v, want an error with %q", text, err, want)
		}
	}
}

func TestGatherExpressions(t *testing.T) {
	result, _ := jsParse([]byte(`{"data":{"orders":[{"id":7,"at":"2026-11-13T09:03:53.5Z"},{"id":9,"at":"2026-11-12 08:00:00"}],"none":null}}`))
	input, _ := jsParse([]byte(`{"store":"north","limit":25}`))
	env := gatherEnv{now: time.Date(2026, 11, 29, 8, 30, 0, 0, time.UTC), input: input, results: map[string]any{"latest": result}, failed: map[string]bool{"broken": true}}
	text := map[string]string{
		"${now | date}":                                              "2026-11-29",
		"${now | add:-7d | date}":                                    "2026-11-22",
		"${now | start:month | date}":                                "2026-11-01",
		"${now | start:week | datetime}":                             "2026-11-23T00:00:00",
		"${now | add:-1mo | start:year | date}":                      "2026-01-01",
		"${latest.data.orders.0.at | date}":                          "2026-11-13",
		"${latest.data.orders.last.at | add:12h | datetime}":         "2026-11-12T20:00:00",
		"${latest.data.orders.first.at | start:day | add:1d | date}": "2026-11-14",
		"from ${input.store} take ${input.limit}":                    "from north take 25",
		"in: ${latest.data.orders | pluck:id | json}":                "in: [7,9]",
		"${latest.data.orders | pluck:id | limit:1 | join:;}":        "7",
	}
	for expr, want := range text {
		got, err := env.render(expr)
		if err != nil || got != want {
			t.Errorf("%s = %v, %v; want %s", expr, got, err, want)
		}
	}
	whole, err := env.render(jsObjOf("ids", "${latest.data.orders | pluck:id}", "n", "${input.limit}"))
	if err != nil || jsStringify(whole, false) != `{"ids":[7,9],"n":25}` {
		t.Errorf("typed values: %s, %v", jsStringify(whole, false), err)
	}
	fails := map[string]string{
		"${latest.data.missing}":         "does not exist",
		"${latest.data.orders.5.id}":     "outside the list",
		"${latest.data.orders.id}":       "a list takes a number",
		"${latest.data.none}":            "has no value",
		"${broken.data}":                 "did not succeed",
		"${input.store | date}":          "is not a date",
		"${now | add:soon}":              "add needs a span",
		"${latest.data.orders.0 | date}": "is not a date",
	}
	for expr, want := range fails {
		if _, err := env.render(expr); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want an error with %q", expr, err, want)
		}
	}
}

func TestGatherPlanRunsCallsInOrderAndKeepsGoingAfterAFailure(t *testing.T) {
	plan := mustPlan(t, `{"calls":[
		{"id":"latest","tool":"mcp_neko_graphjin_execute_graphql","input":{"query":"{ orders(limit:1){ at } }"}},
		{"id":"day","tool":"mcp_neko_graphjin_execute_graphql","input":{"query":"{ orders(where:{at:{gte:\"${latest.data.orders.0.at | date}\"}}){ id } }"}},
		{"id":"down","tool":"web_fetch","input":{"url":"https://status.test/${input.store}"}},
		{"id":"after","tool":"web_fetch","input":{"url":"https://status.test/${down.id}"}}
	]}`)
	var asked []string
	var events []string
	input, _ := jsParse([]byte(`{"store":"north"}`))
	out := runGatherPlan(context.Background(), plan, gatherRun{Now: time.Now(), Input: input,
		Emit: func(_ context.Context, event any) error {
			events = append(events, jsStringify(event, false))
			return nil
		},
		Call: func(_ context.Context, tool string, in *jsObj) (string, error) {
			asked = append(asked, tool+" "+jsStringify(in, false))
			switch {
			case tool == "web_fetch":
				return "", errors.New("the host refused the request")
			case strings.Contains(jsStringify(in, false), "limit:1"):
				return `{"data":{"orders":[{"at":"2026-11-13T09:03:53Z"}]}}`, nil
			}
			return `{"data":{"orders":[{"id":1},{"id":2}]}}`, nil
		}})
	wantAsked := []string{
		`mcp_neko_graphjin_execute_graphql {"query":"{ orders(limit:1){ at } }"}`,
		`mcp_neko_graphjin_execute_graphql {"query":"{ orders(where:{at:{gte:\"2026-11-13\"}}){ id } }"}`,
		`web_fetch {"url":"https://status.test/north"}`,
	}
	if strings.Join(asked, "\n") != strings.Join(wantAsked, "\n") {
		t.Fatalf("calls:\n%s", strings.Join(asked, "\n"))
	}
	if len(out.Results) != 4 || !out.Results[0].OK || !out.Results[1].OK || out.Results[2].OK || out.Results[3].OK {
		t.Fatalf("results %+v", out.Results)
	}
	if f := out.failures(); len(f) != 2 || !strings.Contains(f[0], "the host refused") || !strings.Contains(f[1], "call down did not succeed") {
		t.Fatalf("failures %v", f)
	}
	if len(events) != 8 {
		t.Fatalf("events: %d", len(events))
	}
	for _, e := range events {
		if !strings.Contains(e, `"learned":true`) {
			t.Errorf("an event lacks the learned mark: %s", e)
		}
	}
	if !strings.Contains(events[5], `"failed":true`) || !strings.Contains(events[1], `"result":"{\"data\"`) {
		t.Errorf("end events: %s\n%s", events[1], events[5])
	}
}

type gatherFake struct {
	*fakeTools
	answer func(in graphjinToolCall) (any, error)
	writes func(in graphjinToolCall) bool
}

func (f *gatherFake) callGraphjinTool(_ context.Context, in graphjinToolCall) (any, error) {
	return f.answer(in)
}

func (f *gatherFake) planGraphjinMutation(_ context.Context, in graphjinToolCall) (*graphjinMutationPlan, error) {
	if f.writes != nil && f.writes(in) {
		return &graphjinMutationPlan{}, nil
	}
	return nil, nil
}

func gatherToolList() any {
	v, _ := jsParse([]byte(`[{"name":"execute_graphql","inputSchema":{"type":"object","properties":{"query":{"type":"string"}}}},
		{"name":"execute_saved_query","inputSchema":{"type":"object","properties":{"name":{"type":"string"}}}}]`))
	return v
}

func textResult(text string, isError bool) any {
	r := jsObjOf("content", []any{jsObjOf("type", "text", "text", text)})
	if isError {
		r.set("isError", true)
	}
	return r
}

func TestGatherCallerUsesTheRunToolsAndRefusesWrites(t *testing.T) {
	var seen []string
	fake := &gatherFake{fakeTools: &fakeTools{gjTools: gatherToolList()},
		answer: func(in graphjinToolCall) (any, error) {
			seen = append(seen, in.Name)
			switch q, _ := jsGet(in.Arguments, "query").(string); {
			case strings.Contains(q, "broken"):
				return textResult(`{"errors":[{"message":"no such column"}]}`, false), nil
			case strings.Contains(q, "denied"):
				return textResult("not allowed", true), nil
			}
			return textResult(`{"data":{"orders":[{"id":1}]}}`, false), nil
		},
		writes: func(in graphjinToolCall) bool { return in.Name == "execute_saved_query" }}
	b := turnBinding{OrgID: "org", RunID: "11111111-1111-4111-8111-111111111111", Kind: "workflow", WorkflowRunID: "wr"}
	tools, err := turnTools(b, fake, []string{"neko_graphjin", "neko_memory"})
	if err != nil {
		t.Fatal(err)
	}
	call := gatherCallerFor(b, fake, tools)
	ctx := context.Background()
	if text, err := call(ctx, "mcp_neko_graphjin_execute_graphql", jsObjOf("query", "{ orders { id } }")); err != nil || text != `{"data":{"orders":[{"id":1}]}}` {
		t.Fatalf("read: %q %v", text, err)
	}
	refused := map[string][2]any{
		"would write":            {"mcp_neko_graphjin_execute_saved_query", jsObjOf("name", "close_orders")},
		"not a read query":       {"mcp_neko_graphjin_execute_graphql", jsObjOf("query", "mutation { orders(delete:true){ id } }")},
		"no such column":         {"mcp_neko_graphjin_execute_graphql", jsObjOf("query", "{ broken { id } }")},
		"not allowed":            {"mcp_neko_graphjin_execute_graphql", jsObjOf("query", "{ denied { id } }")},
		"no allowed web hosts":   {"web_fetch", jsObjOf("url", "https://x.test")},
		"a plan cannot call":     {"terminal", jsObjOf("command", "ls")},
		"cannot call mcp_neko_m": {"mcp_neko_memory_save", jsObjOf("text", "remember this")},
	}
	for want, c := range refused {
		if _, err := call(ctx, c[0].(string), c[1].(*jsObj)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want an error with %q", c[0], err, want)
		}
	}
	if strings.Join(seen, ",") != "execute_graphql,execute_graphql,execute_graphql" {
		t.Errorf("the source saw %v", seen)
	}
}

func TestFormatGatheredCutsALargeResultAndKeepsTheFile(t *testing.T) {
	org := t.TempDir()
	dir := filepath.Join(org, "runs", "r1")
	big := strings.Repeat("x", gatherResultChars+500)
	block := formatGathered(gatherOutcome{Results: []gatherResult{
		{ID: "small", Tool: "web_fetch", Input: jsObjOf("url", "https://x.test"), OK: true, Text: `{"ok":true}`},
		{ID: "big", Tool: "web_fetch", Input: jsObjOf("url", "https://y.test"), OK: true, Text: big},
		{ID: "bad", Tool: "web_fetch", Input: jsObjOf("url", "https://z.test"), Error: "refused"},
	}}, org, dir, "")
	for _, want := range []string{"<gathered_data>", `<call id="small" tool="web_fetch" status="ok">`, `result:` + "\n" + `{"ok":true}`,
		"… 500 more characters; the full result is in the file runs/r1/gathered/big.json of the working directory",
		`<call id="bad" tool="web_fetch" status="failed">`, "error: refused"} {
		if !strings.Contains(block, want) {
			t.Errorf("the block lacks %q", want)
		}
	}
	if saved, err := os.ReadFile(filepath.Join(dir, "gathered", "big.json")); err != nil || string(saved) != big {
		t.Errorf("the full result file: %d bytes, %v", len(saved), err)
	}
	if formatGathered(gatherOutcome{}, org, dir, "") != "" {
		t.Error("an empty outcome gives a block")
	}
}

func TestDataCallsCountTerminalWorkAndSkipPlanCalls(t *testing.T) {
	calls := []tracedCall{
		{Name: "mcp_neko_graphjin_execute_graphql", Learned: true},
		{Name: "mcp_neko_graphjin_execute_graphql"},
		{Name: "terminal"},
		{Name: "execute"},
		{Name: "file_write"},
		{Name: "mcp_neko_workflow_output_emit"},
	}
	if n := dataCalls(calls); n != 3 {
		t.Fatalf("data calls: %d", n)
	}
}

func TestPagedCallsNameThePlanCallsThatReturnAPage(t *testing.T) {
	plan := mustPlan(t, `{"calls":[
		{"id":"latest","tool":"mcp_neko_graphjin_execute_graphql","input":{"query":"{ orders(limit:1){ at } }"},"page_ok":true},
		{"id":"lines","tool":"mcp_neko_graphjin_execute_graphql","input":{"query":"{ orders(limit:100){ id } }"}},
		{"id":"totals","tool":"mcp_neko_graphjin_execute_graphql","input":{"query":"{ orders { sum_total } }"}}]}`)
	if !plan.Calls[0].PageOK || plan.Calls[1].PageOK || !strings.Contains(jsStringify(plan.js(), false), `"page_ok":true`) {
		t.Fatalf("page marks: %+v", plan.Calls)
	}
	page := `{"data":{"orders":[{"id":1}]},"truncation":{"message":"orders returned 100 rows and reached its row limit (100)"}}`
	out := gatherOutcome{Results: []gatherResult{{ID: "latest", OK: true, Text: page}, {ID: "lines", OK: true, Text: page},
		{ID: "totals", OK: true, Text: `{"data":{"orders":[{"sum_total":9}]}}`}}}
	paged := pagedCalls(plan, out)
	if len(paged) != 1 || paged[0] != "call lines: orders returned 100 rows and reached its row limit (100)" {
		t.Fatalf("paged calls: %v", paged)
	}
}
