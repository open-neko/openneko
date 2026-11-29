package webfront

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/open-neko/neko/apps/openneko/internal/secretenv"
	"github.com/open-neko/openneko/apps/ax-harness/sandbox"
)

// A gather plan brings a workflow's data. Some workflows then compute: the
// agent writes scripts in the terminal, corrects them and runs them again on
// every run. The computing script fixes that work. It is Python that reads
// the plan's results from files and prints the figures of the output. It
// runs in the sandbox, with no data access and no network of its own.

const (
	gatherScriptTries    = 2
	gatherScriptSeconds  = 120
	gatherScriptOutput   = 200_000
	gatherScriptChars    = 40_000
	gatherSummaryChars   = 30_000
	gatherScriptFile     = "compute.py"
	gatherScriptCommand  = "python3 gathered/" + gatherScriptFile
	gatherFileHead       = 3_000
	gatherAgentCode      = 6_000
	gatherFigureFresh    = 6 * time.Hour
	gatherResultWithCalc = 2_000
)

// writeGatherFiles puts each result of the plan in gathered/<call id>.json of
// the run folder, and the run's time and trigger input in gathered/run.json.
func writeGatherFiles(runRoot string, out gatherOutcome, now time.Time, input any) error {
	dir := filepath.Join(runRoot, "gathered")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, r := range out.Results {
		if !r.OK {
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, r.ID+".json"), []byte(r.Text), 0o644); err != nil {
			return err
		}
	}
	if input == nil {
		input = &jsObj{}
	}
	run := jsObjOf("now", now.UTC().Format(time.RFC3339), "input", input)
	return os.WriteFile(filepath.Join(dir, "run.json"), []byte(jsStringify(run, false)), 0o644)
}

// runGatherScript runs the script in the sandbox from the run folder and
// gives what it printed.
func (a *API) runGatherScript(ctx context.Context, orgRoot, runRoot, org, label, script string) (string, error) {
	if a.gatherScriptRun != nil {
		return a.gatherScriptRun(ctx, orgRoot, runRoot, org, label, script)
	}
	cfg := sandbox.ConfigFromEnv(secretenv.Get)
	if !cfg.Enabled() {
		return "", errors.New("no sandbox is connected")
	}
	if err := os.WriteFile(filepath.Join(runRoot, "gathered", gatherScriptFile), []byte(script), 0o644); err != nil {
		return "", err
	}
	client, err := sandbox.NewClient(cfg, orgRoot)
	if err != nil {
		return "", err
	}
	defer client.Close()
	if err := client.SetEgress(sandbox.Egress{Org: org, Label: label}); err != nil {
		return "", err
	}
	res, err := client.ExecIn(ctx, runRoot, "exec "+gatherScriptCommand, "", nil, gatherScriptSeconds, gatherScriptOutput)
	switch {
	case err != nil:
		return "", err
	case res.TimedOut:
		return "", errors.New("the script ran longer than " + strconv.Itoa(gatherScriptSeconds) + " seconds")
	case res.ExitCode != 0:
		return "", errors.New("the script ended with exit code " + strconv.Itoa(res.ExitCode) + ":\n" + utf16Tail(res.Output, 1_500))
	}
	return res.Output, nil
}

// gatherSummary checks what a script printed: one JSON object of a size
// that an agent can read.
func gatherSummary(output string) (string, error) {
	v, err := parseAgentJSON(output)
	if err != nil {
		return "", errors.New("the script must print one JSON object and nothing else; it printed: " + jsSlice(jsTrim(output), 400))
	}
	obj, ok := v.(*jsObj)
	if !ok || len(obj.keys) == 0 {
		return "", errors.New("the script must print one JSON object with the figures")
	}
	text := jsStringify(obj, false)
	if n := utf16Len(text); n > gatherSummaryChars {
		return "", errors.New("the script printed " + groupThousands(n) + " characters; the limit is " + groupThousands(gatherSummaryChars) + ". Print only the figures and rows that the output needs")
	}
	return text, nil
}

var scriptFence = regexp.MustCompile("(?s)```(?:python|py)?[ \\t]*\\n(.*?)\\n```")

func extractGatherScript(text string) (string, error) {
	code := text
	if m := scriptFence.FindStringSubmatch(text); m != nil {
		code = m[1]
	}
	code = strings.TrimSpace(code)
	switch {
	case code == "":
		return "", errors.New("the reply holds no script")
	case utf16Len(code) > gatherScriptChars:
		return "", errors.New("the script is longer than " + groupThousands(gatherScriptChars) + " characters")
	case !strings.Contains(code, "gathered"):
		return "", errors.New("the script must read its data from the gathered folder")
	}
	return code + "\n", nil
}

var figureText = regexp.MustCompile(`\d[\d,]*(?:\.\d+)?`)

func figures(text string) []float64 {
	var out []float64
	seen := map[float64]bool{}
	for _, m := range figureText.FindAllString(text, -1) {
		plain := strings.ReplaceAll(m, ",", "")
		if len(strings.ReplaceAll(plain, ".", "")) < 3 {
			continue
		}
		if f, err := strconv.ParseFloat(plain, 64); err == nil && !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	return out
}

// figureGap compares the figures of a workflow output with the figures that
// a script printed for about the same data. It gives a reason when under a
// third of the output's figures are in the script's summary.
func figureGap(output, summary string) string {
	want, have := figures(output), figures(summary)
	if len(want) < 5 {
		return ""
	}
	var missing []string
	for _, w := range want {
		found := false
		for _, h := range have {
			if math.Abs(w-h) <= math.Max(0.01, 0.005*math.Abs(w)) {
				found = true
				break
			}
		}
		if !found {
			missing = append(missing, jsNumberText(w))
		}
	}
	if (len(want)-len(missing))*3 >= len(want) {
		return ""
	}
	return "the script's figures do not match the workflow's last output. The output shows these figures and the script does not: " +
		strings.Join(missing[:min(10, len(missing))], ", ")
}

// freshOutput gives the output that a new script's figures are compared
// with: the latest output of a run from the last hours. An output that the
// agent computed with no plan comes first, because it does not depend on the
// plan's data.
func freshOutput(runs []tracedRun, now time.Time) string {
	planned := ""
	for _, r := range runs {
		if r.Status != "completed" || len(r.Outputs) == 0 || now.Sub(r.Started) > gatherFigureFresh {
			continue
		}
		own := true
		for _, c := range r.Calls {
			own = own && !c.Learned
		}
		text := strings.Join(r.Outputs, "\n")
		if own {
			return text
		}
		if planned == "" {
			planned = text
		}
	}
	return planned
}

// learnGatherScript asks the model for the computing script of the workflow's
// plan, checks it in the sandbox on fresh results of the plan, and stores it
// for trial. A script that fails the check goes back to the model.
func (a *API) learnGatherScript(ctx context.Context, wf workflowRecord) {
	done := context.WithoutCancel(ctx)
	finish := func(script string, refused bool, cause error) {
		row, err := a.gatherRowFor(done, wf.ID)
		if err != nil || row == nil {
			return
		}
		st := row.Stats
		switch {
		case cause == nil:
			st = gatherStats{ScriptFails: st.ScriptFails, LearnUsage: st.LearnUsage}
			stats, _ := json.Marshal(st)
			log.Printf("[gather] workflow %s: script stored for trial", wf.ID)
			_, err = a.DB.Exec(done, `update workflow_gather set script = $2, status = 'trial', stats = $3::jsonb, last_error = null,
				learning_started_at = null, updated_at = now() where workflow_id::text = $1`, wf.ID, script, string(stats))
		case refused:
			st.ScriptFails++
			st.NeedScript = false
			stats, _ := json.Marshal(st)
			log.Printf("[gather] workflow %s: no script: %v", wf.ID, cause)
			_, err = a.DB.Exec(done, `update workflow_gather set stats = $2::jsonb, last_error = $3, learning_started_at = null, updated_at = now()
				where workflow_id::text = $1`, wf.ID, string(stats), jsSlice(cause.Error(), 2000))
		default:
			log.Printf("[gather] workflow %s: the script learning did not finish: %v", wf.ID, cause)
			_, err = a.DB.Exec(done, `update workflow_gather set last_error = $2, updated_at = now() where workflow_id::text = $1`,
				wf.ID, jsSlice(cause.Error(), 2000))
		}
		if err != nil {
			log.Printf("[gather] workflow %s: could not store the script state: %v", wf.ID, err)
		}
	}
	plan, _ := a.gatherPlanFor(ctx, wf)
	if plan == nil {
		finish("", true, errors.New("the workflow has no plan in use"))
		return
	}
	runs, err := a.recentTracedRuns(ctx, wf.ID, gatherLearnRuns)
	if err != nil {
		finish("", false, err)
		return
	}
	var input any
	if len(runs) > 0 {
		input = runs[0].Payload
	}
	lastOutput := freshOutput(runs, time.Now())
	jobID := randomUUID()
	ws, cleanup, err := isolatedJobWorkspace("gather-script-" + jobID)
	if err != nil {
		finish("", false, err)
		return
	}
	defer cleanup()
	out, err := a.checkGatherPlan(ctx, wf, jobID, *plan, input)
	if err == nil {
		if f := out.failures(); len(f) > 0 {
			err = errors.New("the plan's calls failed: " + strings.Join(f, "; "))
		}
	}
	if err == nil {
		err = writeGatherFiles(ws.RunRoot, out, time.Now(), input)
	}
	if err != nil {
		finish("", false, err)
		return
	}
	if paged := pagedCalls(*plan, out); len(paged) > 0 {
		// A script must not compute from a page. The plan is learned again.
		reason := "these calls of the plan returned a page and not all rows:\n" + strings.Join(paged, "\n") + "\n" + pagedAdvice
		log.Printf("[gather] workflow %s: the plan returns a page; it is learned again", wf.ID)
		if _, err := a.DB.Exec(done, `update workflow_gather set status = 'rejected', script = null, stats = '{}'::jsonb, last_error = $2,
			learning_started_at = null, updated_at = now() where workflow_id::text = $1`, wf.ID, reason); err != nil {
			log.Printf("[gather] workflow %s: could not store the plan state: %v", wf.ID, err)
		}
		return
	}
	var script string
	var refused error
	check := func(text string) (err error) {
		defer func() { refused = err }()
		code, err := extractGatherScript(text)
		if err != nil {
			return err
		}
		printed, err := a.runGatherScript(ctx, ws.OrgRoot, ws.RunRoot, wf.OrgID, jobID, code)
		if err != nil {
			return err
		}
		summary, err := gatherSummary(printed)
		if err != nil {
			return err
		}
		if lastOutput != "" {
			if gap := figureGap(lastOutput, summary); gap != "" {
				return errors.New(gap)
			}
		}
		script = code
		return nil
	}
	ask := a.gatherAsk
	if ask == nil {
		ask = a.runAgentJob
	}
	log.Printf("[gather] workflow %s: learning a script for a plan of %d calls", wf.ID, len(plan.Calls))
	_, err = ask(ctx, agentJob{OrgID: wf.OrgID, RunID: jobID, Label: "gather-script", Prompt: buildGatherScriptPrompt(wf, *plan, out, input, runs),
		TimeoutMs: agentLimitsFor("chat").TimeoutMs, MaxAttempts: gatherMaxAttempts, Validate: check})
	finish(script, err != nil && refused != nil, err)
}

func buildGatherScriptPrompt(wf workflowRecord, plan gatherPlan, out gatherOutcome, input any, runs []tracedRun) string {
	steps, _ := jsParse(wf.Steps)
	var stepLines []string
	for i, s := range jsArray(steps) {
		stepLines = append(stepLines, "  "+strconv.Itoa(i+1)+". "+jsTemplate(jsProp(s, "description")))
	}
	var files []string
	for i, r := range out.Results {
		note := ""
		if i < len(plan.Calls) && plan.Calls[i].PageOK {
			note = "\nnote: this file holds a short list on purpose, not all rows"
		}
		files = append(files, `<file path="gathered/`+r.ID+`.json">`+"\ncall input: "+jsSlice(jsStringify(r.Input, false), gatherTraceInput)+note+
			"\ncontent starts: "+jsSlice(r.Text, gatherFileHead)+"\n</file>")
	}
	if input == nil {
		input = &jsObj{}
	}
	files = append(files, `<file path="gathered/run.json">`+"\ncontent: "+
		jsSlice(jsStringify(jsObjOf("now", time.Now().UTC().Format(time.RFC3339), "input", input), false), gatherTraceInput)+"\n</file>")
	var blocks []string
	for i, r := range runs {
		lines := []string{`<run number="` + strconv.Itoa(i+1) + `" started="` + jsTime(r.Started) + `" status="` + r.Status + `">`}
		for _, c := range r.Calls {
			family := toolFamily(c.Name)
			switch {
			case c.Learned:
			case family == "file_write":
				lines = append(lines, "<file_written>", jsSlice(jsStringify(c.Input, false), gatherAgentCode), "</file_written>")
			case containsString(gatherShellTools, family):
				status := "ok"
				if c.Failed {
					status = "failed"
				}
				lines = append(lines, `<command status="`+status+`">`, jsSlice(jsStringify(c.Input, false), gatherAgentCode),
					"printed: "+jsSlice(orDefault(c.Result, c.Error), gatherTraceResult), "</command>")
			}
		}
		for _, o := range r.Outputs {
			lines = append(lines, "<output>", jsSlice(o, gatherTraceOutput), "</output>")
		}
		blocks = append(blocks, strings.Join(append(lines, "</run>"), "\n"))
	}
	return section("workflow_gather_script",
		"name", wf.Name,
		"goal", orDefault(jsTrim(wf.Goal), "(none)"),
		"steps", orDefault(strings.Join(stepLines, "\n"), "  (none)"),
		"files", strings.Join(files, "\n"),
		"runs", strings.Join(blocks, "\n"))
}
