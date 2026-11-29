package webfront

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/open-neko/neko/apps/openneko/internal/llm"
	"github.com/open-neko/openneko/apps/ax-harness/inference"
)

const gatherQuery = "{ orders(limit:1){ at } }"

// seedGatherRun stores one finished earlier run: three read calls, one of
// them a failed try, and the output call.
func seedGatherRun(t *testing.T, db *pgxpool.Pool, n int) (workflowRun, workRun string) {
	t.Helper()
	workflowRun = fmt.Sprintf("c1000000-0000-4000-8000-00000000000%d", n)
	workRun = fmt.Sprintf("c2000000-0000-4000-8000-00000000000%d", n)
	seed(t, db, `insert into work_run (id, org_id, thread_id, backend, actor_role, status) values ($1, 'org', $2, 'ax', 'service', 'completed')`, workRun, wfTurnThread)
	seed(t, db, `insert into workflow_run (id, org_id, workflow_id, thread_id, work_run_id, trigger_kind, trigger_payload, status, created_at, telemetry_summary)
		values ($1, 'org', $2, $3, $4, 'cron', '{"store":"north"}', 'completed', now() - make_interval(days => $5), '{"usage":{"totalTokens":90000}}')`,
		workflowRun, wfTurnWorkflow, wfTurnThread, workRun, n)
	event := func(kind, payload string) {
		seed(t, db, `insert into work_run_event (org_id, thread_id, run_id, kind, payload) values ('org', $1, $2, $3, $4::jsonb)`, wfTurnThread, workRun, kind, payload)
	}
	tool := "mcp_neko_graphjin_execute_graphql"
	event("tool_start", `{"type":"tool_start","id":"a","name":"`+tool+`","input":{"query":"{ orders(orderBy:{at:desc}){ at } }"}}`)
	event("tool_end", `{"type":"tool_end","id":"a","failed":true,"result":{"content":[{"type":"text","text":"{\"errors\":[{\"message\":\"unknown argument orderBy\"}]}"}]}}`)
	event("tool_start", `{"type":"tool_start","id":"b","name":"`+tool+`","input":{"query":"`+gatherQuery+`"}}`)
	event("tool_end", `{"type":"tool_end","id":"b","result":{"content":["{\n  \"data\": {\n    \"orders\": [{\"at\": \"2026-11-13T09:03:53Z\"}]\n  }\n}"],"is_error":false}}`)
	event("tool_start", `{"type":"tool_start","id":"c","name":"`+tool+`","input":{"query":"{ orders(where:{at:{gte:\"2026-11-13\"}}){ id total } }"}}`)
	event("tool_end", `{"type":"tool_end","id":"c","result":"{\"data\":{\"orders\":[{\"id\":1,\"total\":40}]}}"}`)
	event("tool_start", `{"type":"tool_start","id":"d","name":"mcp_neko_workflow_output_emit","input":{"title":"Stock"}}`)
	event("tool_end", `{"type":"tool_end","id":"d"}`)
	seed(t, db, `insert into workflow_output (org_id, workflow_run_id, work_run_id, kind, title, body) values ('org', $1, $2, 'finding', 'Stock', 'One order of 40 on 13 Nov.')`,
		workflowRun, workRun)
	return workflowRun, workRun
}

func gatherState(t *testing.T, db *pgxpool.Pool) string {
	t.Helper()
	return rowText(t, db, `select concat_ws(' | ', status, attempts, coalesce(baseline->>'dataCalls', '-'), coalesce(stats->>'runs', '-'),
		(learning_started_at is not null)::text, coalesce(last_error, '-')) from workflow_gather where workflow_id = $1`, wfTurnWorkflow)
}

func TestWorkflowLearnsAGatherPlanAndUsesIt(t *testing.T) {
	a, db, wf := workflowTurnFront(t, `[]`)
	ctx := context.Background()
	seed(t, db, `update workflow_run set status = 'running' where id = $1`, wfTurnRun)
	var lastRun, lastWork string
	for n := 3; n >= 1; n-- {
		lastRun, lastWork = seedGatherRun(t, db, n)
	}

	// A run that failed before its first call teaches nothing.
	seed(t, db, `insert into work_run (id, org_id, thread_id, backend, actor_role, status) values ('c2000000-0000-4000-8000-000000000009', 'org', $1, 'ax', 'service', 'failed')`, wfTurnThread)
	seed(t, db, `insert into workflow_run (id, org_id, workflow_id, thread_id, work_run_id, trigger_kind, status, error)
		values ('c1000000-0000-4000-8000-000000000009', 'org', $1, $2, 'c2000000-0000-4000-8000-000000000009', 'cron', 'failed', 'model_http_400')`, wfTurnWorkflow, wfTurnThread)

	type learnCall struct {
		runs     []tracedRun
		baseline gatherBaseline
	}
	started := make(chan learnCall, 4)
	a.gatherLearn = func(_ context.Context, _ workflowRecord, _ string, runs []tracedRun, baseline gatherBaseline, _ string) {
		started <- learnCall{runs, baseline}
	}
	if err := a.gatherAfterRun(ctx, wf, lastRun, lastWork); err != nil {
		t.Fatal(err)
	}
	var learn learnCall
	select {
	case learn = <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the learning did not start after three runs")
	}
	if len(learn.runs) != 3 || learn.baseline.DataCalls == nil || *learn.baseline.DataCalls != 3 || learn.baseline.Tokens == nil || *learn.baseline.Tokens != 90000 || len(learn.runs[0].Calls) != 4 || !learn.runs[0].Calls[0].Failed ||
		learn.runs[0].Calls[1].Result != `{"data":{"orders":[{"at":"2026-11-13T09:03:53Z"}]}}` ||
		learn.runs[0].Calls[2].Result != `{"data":{"orders":[{"id":1,"total":40}]}}` || learn.runs[0].Outputs[0] != "Stock\nOne order of 40 on 13 Nov." {
		t.Fatalf("the learning got %d runs, baseline %+v, calls %+v, outputs %v", len(learn.runs), learn.baseline, learn.runs[0].Calls, learn.runs[0].Outputs)
	}
	if got := gatherState(t, db); got != "none | 0 | - | - | true | -" {
		t.Fatalf("row after the start: %s", got)
	}
	if err := a.gatherAfterRun(ctx, wf, lastRun, lastWork); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
		t.Fatal("a second learning started while the first holds the lease")
	case <-time.After(200 * time.Millisecond):
	}

	sourceDown := false
	var asked []string
	fake := &gatherFake{fakeTools: &fakeTools{gjTools: gatherToolList()}, answer: func(in graphjinToolCall) (any, error) {
		q, _ := jsGet(in.Arguments, "query").(string)
		asked = append(asked, q)
		switch {
		case sourceDown || strings.Contains(q, "orderBy"):
			return textResult(`{"errors":[{"message":"unknown argument orderBy"}]}`, false), nil
		case q == gatherQuery:
			return textResult(`{"data":{"orders":[{"at":"2026-11-20T10:00:00Z"}]}}`, false), nil
		}
		return textResult(`{"data":{"orders":[{"id":7,"total":90}]}}`, false), nil
	}}
	a.gatherTools = func(turnBinding) toolBackend { return fake }
	good := `{"calls":[{"id":"latest","tool":"mcp_neko_graphjin_execute_graphql","input":{"query":"` + gatherQuery + `"}},
		{"id":"day","tool":"mcp_neko_graphjin_execute_graphql","input":{"query":"{ orders(where:{at:{gte:\"${latest.data.orders.0.at | date}\"}}){ id total } }"}}]}`
	var prompt string
	var rejected []string
	ask := func(_ context.Context, j agentJob) (string, error) {
		prompt = j.Prompt
		for _, reply := range []string{
			`{"calls":[{"id":"x","tool":"mcp_neko_graphjin_execute_graphql","input":{"query":"mutation { orders(delete:true){ id } }"}}]}`,
			`{"calls":[{"id":"x","tool":"mcp_neko_graphjin_execute_graphql","input":{"query":"{ orders(orderBy:{at:desc}){ at } }"}}]}`,
			"```json\n" + good + "\n```",
		} {
			err := j.Validate(reply)
			if err == nil {
				return reply, nil
			}
			rejected = append(rejected, err.Error())
		}
		return "", fmt.Errorf("no plan passed")
	}
	// A model that does not answer leaves the state as it is.
	a.gatherAsk = func(context.Context, agentJob) (string, error) {
		return "", fmt.Errorf("ax run failed: model_http_400")
	}
	a.learnGather(ctx, wf, gatherHash(wf), learn.runs, learn.baseline, "")
	if got := gatherState(t, db); got != "none | 0 | - | - | true | ax run failed: model_http_400" {
		t.Fatalf("row after a model failure: %s", got)
	}
	a.gatherAsk = ask
	a.learnGather(ctx, wf, gatherHash(wf), learn.runs, learn.baseline, "")
	if len(rejected) != 2 || !strings.Contains(rejected[0], "read query") || !strings.Contains(rejected[1], "the plan failed its check run:\ncall x failed:") {
		t.Fatalf("rejected replies: %v", rejected)
	}
	for _, want := range []string{"name: Low stock", "goal: Keep stock up", `<run number="1"`, `trigger_input: {"store":"north"}`,
		`tool="mcp_neko_graphjin_execute_graphql" status="failed"`, `result: {"data":{"orders":[{"id":1,"total":40}]}}`, "One order of 40 on 13 Nov.",
		"web_fetch for these hosts: api.example.com", "Write ${...} inside any string"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the learning prompt lacks %q", want)
		}
	}
	if got := gatherState(t, db); got != "trial | 1 | 3 | 0 | false | -" {
		t.Fatalf("row after the learning: %s", got)
	}

	asked = nil
	var seedMessage string
	o := workflowTurnOpts(wf, &eventLog{})
	o.runCore = func(ctx context.Context, in agentCoreInput) (axRunResult, error) {
		seedMessage = in.UserMessage
		_ = in.Emit(ctx, jsObjOf("type", "message", "role", "assistant", "content", "One order of 90."))
		return axRunResult{Status: "completed", FinalText: "One order of 90."}, nil
	}
	base, cancel := context.WithCancelCause(ctx)
	run, err := a.beginWorkflowRun(base, cancel, "org", o)
	if err != nil {
		t.Fatal(err)
	}
	if res, err := run(); err != nil || res.Status != "completed" {
		t.Fatalf("the run with the plan: %+v, %v", res, err)
	}
	wantAsked := []string{gatherQuery, `{ orders(where:{at:{gte:"2026-11-20"}}){ id total } }`}
	if strings.Join(asked, "\n") != strings.Join(wantAsked, "\n") {
		t.Fatalf("the plan asked the source:\n%s", strings.Join(asked, "\n"))
	}
	for _, want := range []string{"<gathered_data>", `<call id="day" tool="mcp_neko_graphjin_execute_graphql" status="ok">`,
		`{"data":{"orders":[{"id":7,"total":90}]}}`} {
		if !strings.Contains(seedMessage, want) {
			t.Errorf("the agent's first message lacks %q:\n%s", want, seedMessage)
		}
	}
	if n := rowText(t, db, `select count(*)::text from work_run_event where run_id = $1 and kind = 'tool_start' and payload->>'learned' = 'true'`, wfTurnWorkRun); n != "2" {
		t.Errorf("stored learned calls: %s", n)
	}
	if got := gatherState(t, db); got != "active | 1 | 3 | 1 | false | -" {
		t.Fatalf("row after the first run with the plan: %s", got)
	}

	row, err := a.gatherRowFor(ctx, wf.ID)
	if err != nil {
		t.Fatal(err)
	}
	// A run that failed before the agent's first call does not count against the plan.
	if err := a.judgeGather(ctx, wf.ID, row, wfTurnWorkRun, "failed", []tracedCall{{Name: "mcp_neko_graphjin_execute_graphql", Learned: true}}, 0, false); err != nil {
		t.Fatal(err)
	}
	if got := gatherState(t, db); got != "active | 1 | 3 | 1 | false | -" {
		t.Fatalf("row after a run that the model did not start: %s", got)
	}
	// One run that uses more of the model than before is a warning; the next good run clears it.
	costly := []tracedCall{{Name: "mcp_neko_graphjin_execute_graphql", Learned: true}, {Name: "mcp_neko_workflow_output_emit"}}
	if err := a.judgeGather(ctx, wf.ID, row, wfTurnWorkRun, "completed", costly, 250000, false); err != nil {
		t.Fatal(err)
	}
	if got := rowText(t, db, `select status || ' ' || (stats->>'bad') from workflow_gather where workflow_id = $1`, wfTurnWorkflow); got != "active 1" {
		t.Fatalf("row after a costly run: %s", got)
	}
	if row, err = a.gatherRowFor(ctx, wf.ID); err != nil {
		t.Fatal(err)
	}
	if err := a.judgeGather(ctx, wf.ID, row, wfTurnWorkRun, "completed", costly, 40000, false); err != nil {
		t.Fatal(err)
	}
	if got := rowText(t, db, `select status || ' ' || (stats->>'bad') from workflow_gather where workflow_id = $1`, wfTurnWorkflow); got != "active 0" {
		t.Fatalf("row after a good run: %s", got)
	}
	if row, err = a.gatherRowFor(ctx, wf.ID); err != nil {
		t.Fatal(err)
	}
	bad := []tracedCall{{Name: "mcp_neko_graphjin_execute_graphql", Learned: true, Failed: true, Error: "unknown column at"}}
	for i := 0; i < 2; i++ {
		if err := a.judgeGather(ctx, wf.ID, row, wfTurnWorkRun, "completed", bad, 0, false); err != nil {
			t.Fatal(err)
		}
		if row, err = a.gatherRowFor(ctx, wf.ID); err != nil {
			t.Fatal(err)
		}
	}
	if got := gatherState(t, db); !strings.HasPrefix(got, "rejected | 1 | 3 | 5 | false | in a run, 1 of the plan's calls failed: unknown column at") {
		t.Fatalf("row after two failed runs: %s", got)
	}
	if gatherPlanOf(a, wf) != nil {
		t.Error("a rejected plan still runs")
	}

	seed(t, db, `update workflow_gather set status = 'active' where workflow_id = $1`, wfTurnWorkflow)
	if gatherPlanOf(a, wf) == nil {
		t.Fatal("an active plan does not run")
	}
	changed := wf
	changed.Goal = "Keep stock above the floor"
	if gatherPlanOf(a, changed) != nil {
		t.Error("the plan runs for a changed workflow")
	}
	seed(t, db, `update workflow_gather set enabled = false where workflow_id = $1`, wfTurnWorkflow)
	if gatherPlanOf(a, wf) != nil {
		t.Error("the plan runs while the learning is off for the workflow")
	}
	t.Setenv("OPENNEKO_WORKFLOW_GATHER", "off")
	seed(t, db, `update workflow_gather set enabled = true where workflow_id = $1`, wfTurnWorkflow)
	if gatherPlanOf(a, wf) != nil {
		t.Error("the plan runs while OPENNEKO_WORKFLOW_GATHER is off")
	}
}

func TestWorkflowGatherRoute(t *testing.T) {
	f, db, wf := workflowTurnFrontHTTP(t, `[]`)
	path := "/api/v1/workflows/" + wf.ID + "/gather"
	admin := sessionCookie("admin")
	w := call(f, "GET", path, "", admin)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"enabled":true,"status":"none","learning":false,"calls":[]`) {
		t.Fatalf("no plan yet: %d %s", w.Code, w.Body.String())
	}
	seed(t, db, `insert into workflow_gather (workflow_id, org_id, status, plan, attempts, baseline, stats, learned_at) values ($1, 'org', 'active',
		'{"calls":[{"id":"latest","tool":"web_fetch","input":{"url":"https://api.example.com/x"}}]}', 1, '{"dataCalls":6}',
		'{"runs":1,"recent":[{"run":"r1","status":"completed","dataCalls":1,"planned":1,"failed":0}]}', '2026-11-29T08:00:00Z')`, wf.ID)
	w = call(f, "GET", path, "", admin)
	for _, want := range []string{`"status":"active"`, `"calls":[{"id":"latest","tool":"web_fetch"`, `"baselineReadCalls":6`,
		`"recentRuns":[{"run":"r1",`, `"dataCalls":1`, `"learnedAt":"2026-11-29T08:00:00.000Z"`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("the state lacks %s: %s", want, w.Body.String())
		}
	}
	if w = call(f, "PATCH", path, `{}`, admin); w.Code != 400 {
		t.Errorf("a patch with no field: %d", w.Code)
	}
	if w = call(f, "PATCH", path, `{"enabled":false}`, admin); w.Code != 200 || !strings.Contains(w.Body.String(), `"enabled":false,"status":"active"`) {
		t.Fatalf("switch off: %d %s", w.Code, w.Body.String())
	}
	if gatherPlanOf(f.API, wf) != nil {
		t.Error("the plan runs after the switch off")
	}
	if w = call(f, "GET", "/api/v1/workflows/e3000000-0000-4000-8000-0000000000ff/gather", "", admin); w.Code != 404 {
		t.Errorf("an unknown workflow: %d %s", w.Code, w.Body.String())
	}
	if w = call(f, "GET", "/api/v1/workflows/"+wf.ID+"/gather", "", nil); w.Code == 200 {
		t.Errorf("a caller with no session reads the state: %d", w.Code)
	}
}

func gatherPlanOf(a *API, wf workflowRecord) *gatherPlan {
	plan, _ := a.gatherPlanFor(context.Background(), wf)
	return plan
}

func TestPlanAssumptionsGoToTheAdminsAsTeamMemories(t *testing.T) {
	f, db, wf := workflowTurnFrontHTTP(t, `[]`)
	a, ctx := f.API, context.Background()
	seed(t, db, `insert into workflow_gather (workflow_id, org_id, status) values ($1, 'org', 'none')`, wf.ID)
	seed(t, db, `insert into team_item_proposal (org_id, kind, target, after, status) values ('org', 'memory', 'new',
		'{"kind":"business_rule","text":"Returned orders carry the status 9 (orders.status = 9).","scope":"global","pinned":true}', 'rejected')`)
	fake := &gatherFake{fakeTools: &fakeTools{gjTools: gatherToolList()}, answer: func(graphjinToolCall) (any, error) {
		return textResult(`{"data":{"orders":[{"total":90}]}}`, false), nil
	}}
	a.gatherTools = func(turnBinding) toolBackend { return fake }
	// The fake decision model links a statement to the known line that holds
	// its marker word.
	markers := map[string]string{"sale is an order": "counts as a sale", "Refunds come off": "net of refunds", "status nine": "status 9"}
	decideFails := false
	decisions := 0
	a.gatherDecide = func(_ context.Context, _ string, program llm.Program, values map[string]any) (llm.Result, error) {
		decisions++
		if err := inference.CheckDecisionSignature(program.Signature); err != nil {
			t.Errorf("the duplicate check is not a decision program: %v", err)
		}
		if decideFails {
			return llm.Result{}, errors.New("no decision route")
		}
		statement, _ := values["statement"].(string)
		known, _ := values["known"].(string)
		for marker, line := range markers {
			if !strings.Contains(statement, marker) {
				continue
			}
			for _, l := range strings.Split(known, "\n") {
				if label, text, ok := strings.Cut(l, ": "); ok && strings.Contains(text, line) {
					return llm.Result{Outputs: map[string]any{"match": label}}, nil
				}
			}
		}
		return llm.Result{Outputs: map[string]any{"match": "none"}}, nil
	}
	plan := `"calls":[{"id":"orders","tool":"mcp_neko_graphjin_execute_graphql","input":{"query":"` + gatherQuery + `"}}]`
	var prompt, refusedWith string
	learn := func(stated ...string) {
		raw, _ := json.Marshal(stated)
		reply := "{" + plan + `,"assumptions":` + string(raw) + "}"
		a.gatherAsk = func(_ context.Context, j agentJob) (string, error) {
			prompt = j.Prompt
			err := j.Validate(reply)
			if err != nil {
				refusedWith = err.Error()
			}
			return reply, err
		}
		refusedWith = ""
		a.learnGather(ctx, wf, gatherHash(wf), nil, gatherBaseline{}, "")
	}
	pending := func() string {
		return rowText(t, db, `select string_agg(after->>'text', ' | ' order by created_at) from team_item_proposal where org_id = 'org' and status = 'pending'`)
	}

	learn("Order totals are in the currency of the order, so dividing by its exchange rate gives US dollars (orders.total / orders.rate).",
		"An order counts as a sale when it has at least one line (order_lines.order_id).")
	if !strings.Contains(prompt, "- Farming: \"Harvest weights are in kilograms") || !strings.Contains(prompt, "WHAT THE TEAM KNOWS ABOUT THE DATA\n- Revenue is net of refunds\n") {
		t.Errorf("the learning prompt lacks the assumption part")
	}
	if got := pending(); got != "Order totals are in the currency of the order, so dividing by its exchange rate gives US dollars (orders.total / orders.rate). | An order counts as a sale when it has at least one line (order_lines.order_id)." {
		t.Fatalf("pending proposals: %s", got)
	}

	// A paraphrase of a pending proposal links to it; a paraphrase of a team rule is skipped.
	learn("A sale is an order with one line or more (order_lines).", "Refunds come off revenue (refunds.amount).")
	if got := pending(); strings.Count(got, " | ") != 1 {
		t.Fatalf("a paraphrase made a new proposal: %s", got)
	}
	sale := rowText(t, db, `select id::text from team_item_proposal where after->>'text' like 'An order counts%'`)
	if got := rowText(t, db, `select assumptions::text from workflow_gather where workflow_id = $1`, wf.ID); got != `[{"text": "An order counts as a sale when it has at least one line (order_lines.order_id).", "proposalId": "`+sale+`"}]` {
		t.Fatalf("the plan's assumptions: %s", got)
	}

	// A plan that restates a rejected assumption is refused.
	learn("A returned order has the status nine (orders.status).")
	if !strings.Contains(refusedWith, `an admin rejected this assumption, so it is wrong: "Returned orders carry the status 9`) {
		t.Fatalf("a restated rejected assumption passed: %q", refusedWith)
	}

	// Without an answer from the decision model, the assumption is proposed.
	decideFails = true
	learn("Each line amount already includes tax (order_lines.amount).")
	if !strings.Contains(pending(), "Each line amount already includes tax") {
		t.Fatalf("a failed duplicate check dropped the assumption: %s", pending())
	}
	decideFails = false
	if decisions == 0 {
		t.Fatal("the duplicate check never asked the decision model")
	}

	// Rejecting an assumption rejects the plans that rest on it.
	learn("An order counts as a sale when it has at least one line (order_lines.order_id).")
	if w := call(f, "POST", "/api/v1/admin/team-proposals/"+sale+"/reject", `{}`, sessionCookie("admin")); w.Code != 200 {
		t.Fatalf("reject: %d %s", w.Code, w.Body.String())
	}
	if got := gatherState(t, db); !strings.HasPrefix(got, `rejected | 0 | - | - | false | An admin rejected an assumption of this plan: "An order counts as a sale`) {
		t.Fatalf("plan after the rejection: %s", got)
	}
	tax := rowText(t, db, `select id::text from team_item_proposal where after->>'text' like 'Each line amount%'`)
	if w := call(f, "POST", "/api/v1/admin/team-proposals/"+tax+"/confirm", `{}`, sessionCookie("admin")); w.Code != 200 {
		t.Fatalf("confirm: %d %s", w.Code, w.Body.String())
	}
	if rules := a.teamRules(ctx, "org"); !slices.Contains(rules, "Each line amount already includes tax (order_lines.amount).") {
		t.Fatalf("team rules after the confirm: %v", rules)
	}
}
