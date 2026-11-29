package webfront

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGatherScriptReplyAndSummaryChecks(t *testing.T) {
	code, err := extractGatherScript("Here it is:\n```python\nimport json\nprint(json.load(open('gathered/a.json')))\n```\n")
	if err != nil || code != "import json\nprint(json.load(open('gathered/a.json')))\n" {
		t.Fatalf("fenced script: %q %v", code, err)
	}
	if _, err := extractGatherScript("print('hello')"); err == nil || !strings.Contains(err.Error(), "gathered folder") {
		t.Errorf("a script that reads no data file: %v", err)
	}
	if _, err := extractGatherScript("  "); err == nil {
		t.Error("an empty reply passes")
	}
	if got, err := gatherSummary("{\n \"orders\": 8, \"revenue\": 8708.77}\n"); err != nil || got != `{"orders":8,"revenue":8708.77}` {
		t.Errorf("summary: %q %v", got, err)
	}
	for text, want := range map[string]string{
		"Traceback (most recent call last)": "one JSON object",
		"{}":                                "with the figures",
		`{"rows":"` + strings.Repeat("x", gatherSummaryChars) + `"}`: "the limit is",
	} {
		if _, err := gatherSummary(text); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want an error with %q", jsSlice(text, 30), err, want)
		}
	}
}

func TestFigureGapComparesAScriptWithTheLastOutput(t *testing.T) {
	output := "8 orders, revenue $8,708.77 against $3,100.02 before; backlog 43,658 orders; share 73.89%; 289 lines on 2026-11-20"
	if gap := figureGap(output, `{"revenue":8708.77,"before":3100.02,"backlog":43658,"share":73.89,"lines":289,"day":"2026-11-20"}`); gap != "" {
		t.Errorf("matching figures: %s", gap)
	}
	if gap := figureGap(output, `{"revenue":8708.8,"before":3100.0,"backlog":43658}`); gap != "" {
		t.Errorf("rounded figures: %s", gap)
	}
	gap := figureGap(output, `{"revenue":912.5,"before":77.25,"backlog":12}`)
	if !strings.Contains(gap, "do not match") || !strings.Contains(gap, "8708.77") || !strings.Contains(gap, "43658") {
		t.Errorf("other figures: %q", gap)
	}
	if gap := figureGap("3 orders, 12 units", `{"x":1}`); gap != "" {
		t.Errorf("an output with few figures: %s", gap)
	}
}

func TestWorkflowLearnsAComputingScriptForItsPlan(t *testing.T) {
	a, db, wf := workflowTurnFront(t, `[]`)
	ctx := context.Background()
	seed(t, db, `update workflow_run set status = 'running' where id = $1`, wfTurnRun)
	lastRun, lastWork := seedGatherRun(t, db, 1)
	plan := `{"calls":[{"id":"orders","tool":"mcp_neko_graphjin_execute_graphql","input":{"query":"` + gatherQuery + `"}}]}`
	seed(t, db, `insert into workflow_gather (workflow_id, org_id, status, source_hash, plan, attempts, baseline)
		values ($1, 'org', 'active', $2, $3::jsonb, 1, '{"dataCalls":10,"tokens":300000}')`, wf.ID, gatherHash(wf), plan)
	state := func() string {
		return rowText(t, db, `select concat_ws(' | ', status, (script is not null)::text, coalesce(stats->>'needScript', 'false'),
			coalesce(stats->>'scriptFails', '0'), (learning_started_at is not null)::text, coalesce(last_error, '-'))
			from workflow_gather where workflow_id = $1`, wf.ID)
	}
	shell := func(command string) tracedCall {
		return tracedCall{Name: "terminal", Input: jsObjOf("command", command)}
	}
	computing := []tracedCall{{Name: "mcp_neko_graphjin_execute_graphql", Learned: true}, shell("python3 -c 'print(1)'"),
		shell("python3 analyze.py"), shell("python3 analyze.py"), {Name: "mcp_neko_workflow_output_emit"}}

	// Without a terminal, computing in the agent's own calls is judged as before.
	row, _ := a.gatherRowFor(ctx, wf.ID)
	if err := a.judgeGather(ctx, wf.ID, row, lastWork, "completed", computing, 1000, false); err != nil {
		t.Fatal(err)
	}
	if got := state(); got != "active | false | false | 0 | false | -" {
		t.Fatalf("row with no terminal: %s", got)
	}
	// A run that still reads data through the terminal needs a better plan, not a script.
	reading := []tracedCall{{Name: "mcp_neko_graphjin_execute_graphql", Learned: true}, shell("python3 -c 'from neko_data import query'"),
		shell("python3 -c 'from neko_data import query'"), shell("python3 a.py"), shell("python3 a.py"), shell("python3 a.py")}
	row, _ = a.gatherRowFor(ctx, wf.ID)
	if err := a.judgeGather(ctx, wf.ID, row, lastWork, "completed", reading, 1000, true); err != nil {
		t.Fatal(err)
	}
	if got := state(); got != "active | false | false | 0 | false | -" {
		t.Fatalf("row after a run that read data in the terminal: %s", got)
	}
	row, _ = a.gatherRowFor(ctx, wf.ID)
	if err := a.judgeGather(ctx, wf.ID, row, lastWork, "completed", computing, 1000, true); err != nil {
		t.Fatal(err)
	}
	if got := state(); got != "active | false | true | 0 | false | -" {
		t.Fatalf("row after a run that computed in the terminal: %s", got)
	}

	started := make(chan struct{}, 2)
	a.gatherLearnScript = func(context.Context, workflowRecord) { started <- struct{}{} }
	a.gatherLearn = func(context.Context, workflowRecord, string, []tracedRun, gatherBaseline, string) {
		t.Error("a plan learning started in place of the script learning")
	}
	row, _ = a.gatherRowFor(ctx, wf.ID)
	if err := a.maybeLearnGather(ctx, wf, row, gatherHash(wf)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the script learning did not start")
	}

	fake := &gatherFake{fakeTools: &fakeTools{gjTools: gatherToolList()}, answer: func(graphjinToolCall) (any, error) {
		return textResult(`{"data":{"orders":[{"at":"2026-11-20T10:00:00Z","total":90}]}}`, false), nil
	}}
	a.gatherTools = func(turnBinding) toolBackend { return fake }
	var ran []string
	a.gatherScriptRun = func(_ context.Context, _, runRoot, _, _, script string) (string, error) {
		data, err := os.ReadFile(filepath.Join(runRoot, "gathered", "orders.json"))
		if err != nil {
			return "", err
		}
		meta, err := os.ReadFile(filepath.Join(runRoot, "gathered", "run.json"))
		if err != nil || !strings.Contains(string(meta), `"input":{"store":"north"}`) {
			return "", fmt.Errorf("run.json: %s %v", meta, err)
		}
		ran = append(ran, script)
		switch {
		case strings.Contains(script, "boom"):
			return "", errors.New("the script ended with exit code 1:\nKeyError: 'boom'")
		case strings.Contains(script, "chatty"):
			return "done\n", nil
		}
		return `{"orders": 1, "total": 90, "rows": ` + fmt.Sprint(len(data)) + `}`, nil
	}
	good := "import json\nrows = json.load(open('gathered/orders.json'))['data']['orders']\nprint(json.dumps({'orders': len(rows)}))"
	var prompt string
	var rejected []string
	a.gatherAsk = func(_ context.Context, j agentJob) (string, error) {
		prompt = j.Prompt
		for _, reply := range []string{"print('no data')", "open('gathered/orders.json')['boom']", "open('gathered/orders.json') # chatty", "```python\n" + good + "\n```"} {
			err := j.Validate(reply)
			if err == nil {
				return reply, nil
			}
			rejected = append(rejected, err.Error())
		}
		return "", errors.New("no script passed")
	}
	a.learnGatherScript(ctx, wf)
	if len(rejected) != 3 || !strings.Contains(rejected[0], "gathered folder") || !strings.Contains(rejected[1], "KeyError") || !strings.Contains(rejected[2], "one JSON object") {
		t.Fatalf("rejected replies: %v", rejected)
	}
	for _, want := range []string{"name: Low stock", `<file path="gathered/orders.json">`, `content starts: {"data":{"orders":[{"at":"2026-11-20T10:00:00Z","total":90}]}}`,
		`<file path="gathered/run.json">`, "One order of 40 on 13 Nov.", "Print one JSON object and nothing else."} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the script prompt lacks %q", want)
		}
	}
	if got := state(); got != "trial | true | false | 0 | false | -" {
		t.Fatalf("row after the script learning: %s", got)
	}
	if script := rowText(t, db, `select script from workflow_gather where workflow_id = $1`, wf.ID); script != good+"\n" {
		t.Fatalf("stored script: %q", script)
	}

	ran = nil
	var first string
	o := workflowTurnOpts(wf, &eventLog{})
	o.runCore = func(ctx context.Context, in agentCoreInput) (axRunResult, error) {
		first = in.UserMessage
		return axRunResult{Status: "completed", FinalText: "One order of 90."}, nil
	}
	base, cancel := context.WithCancelCause(ctx)
	run, err := a.beginWorkflowRun(base, cancel, "org", o)
	if err != nil {
		t.Fatal(err)
	}
	if res, err := run(); err != nil || res.Status != "completed" {
		t.Fatalf("the run with the script: %+v, %v", res, err)
	}
	if len(ran) != 1 || ran[0] != good+"\n" {
		t.Fatalf("the script ran %d times", len(ran))
	}
	for _, want := range []string{"<gathered_data>", "<computed_summary>", `{"orders":1,"total":90,"rows":`} {
		if !strings.Contains(first, want) {
			t.Errorf("the agent's first message lacks %q:\n%s", want, first)
		}
	}
	if n := rowText(t, db, `select count(*)::text from work_run_event where run_id = $1 and kind = 'tool_end' and payload->>'script' = 'true'
		and payload->>'learned' = 'true' and payload->>'failed' is null`, wfTurnWorkRun); n != "1" {
		t.Errorf("stored script events: %s", n)
	}
	if got := state(); got != "active | true | false | 0 | false | -" {
		t.Fatalf("row after the run with the script: %s", got)
	}

	// A script that fails in a run goes; the plan stays, and one more script is learned.
	row, _ = a.gatherRowFor(ctx, wf.ID)
	failed := []tracedCall{{Name: "mcp_neko_graphjin_execute_graphql", Learned: true},
		{Name: "terminal", Learned: true, Script: true, Failed: true, Error: "exit code 1: KeyError"}, shell("python3 a.py")}
	if err := a.judgeGather(ctx, wf.ID, row, lastRun, "completed", failed, 1000, true); err != nil {
		t.Fatal(err)
	}
	if got := state(); got != "active | false | true | 1 | false | the script failed in a run: exit code 1: KeyError" {
		t.Fatalf("row after a failed script: %s", got)
	}
	row, _ = a.gatherRowFor(ctx, wf.ID)
	if err := a.judgeGather(ctx, wf.ID, row, lastRun, "completed", failed, 1000, true); err == nil {
		row, _ = a.gatherRowFor(ctx, wf.ID)
		if row.Stats.NeedScript || row.Stats.ScriptFails != 2 {
			t.Fatalf("after a second failed script: %+v", row.Stats)
		}
	}
}

func TestFreshOutputPrefersARunWithNoPlan(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	run := func(hoursAgo int, planned bool, status, output string) tracedRun {
		r := tracedRun{Status: status, Started: now.Add(-time.Duration(hoursAgo) * time.Hour), Calls: []tracedCall{{Name: "terminal", Learned: planned}}}
		if output != "" {
			r.Outputs = []string{output}
		}
		return r
	}
	runs := []tracedRun{run(1, true, "completed", "planned"), run(2, false, "failed", "failed"), run(3, false, "completed", "own"), run(9, false, "completed", "old")}
	if got := freshOutput(runs, now); got != "own" {
		t.Errorf("with a fresh run of the agent alone: %q", got)
	}
	if got := freshOutput(runs[:2], now); got != "planned" {
		t.Errorf("with only a planned run: %q", got)
	}
	if got := freshOutput(runs[3:], now); got != "" {
		t.Errorf("with only an old run: %q", got)
	}
}
