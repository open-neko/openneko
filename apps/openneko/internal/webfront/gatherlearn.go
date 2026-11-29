package webfront

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/open-neko/neko/apps/openneko/internal/llm"
)

// OpenNeko learns a workflow's gather plan from the record of its runs. After
// each run it judges the plan that the run used, and it starts to learn a
// plan when the workflow has enough runs and no plan in use.

const (
	gatherLearnRuns    = 4
	gatherBaselineRuns = 12
	gatherMinRuns      = 3
	gatherMinDataCalls = 2
	gatherMaxAttempts  = 3
	gatherWindow       = 45 * 24 * time.Hour
	gatherLease        = 30 * time.Minute
	gatherRetryAfter   = 7 * 24 * time.Hour
	gatherLearnTimeout = 25 * time.Minute
	gatherTraceInput   = 3_000
	gatherTraceResult  = 1_200
	gatherTraceOutput  = 3_000
	gatherExtraCalls   = 3
)

// gatherOn is false when OPENNEKO_WORKFLOW_GATHER is off.
func gatherOn() bool {
	return strings.ToLower(strings.TrimSpace(os.Getenv("OPENNEKO_WORKFLOW_GATHER"))) != "off"
}

// gatherHash changes when the workflow's task changes. A plan holds for one
// hash.
func gatherHash(wf workflowRecord) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{wf.Name, wf.Goal, string(wf.Steps), wf.SystemPromptOverlay,
		strings.Join(wf.NetworkHosts, ",")}, "\x00")))
	return hex.EncodeToString(sum[:8])
}

type gatherRow struct {
	Enabled    bool
	Status     string
	SourceHash string
	Plan       []byte
	Script     string
	Attempts   int
	LastError  string
	Baseline   *float64
	BaseTokens *float64
	Stats      gatherStats
	Stale      bool
}

// gatherBaseline is what a run cost before the plan: the median of the runs
// that the plan was learned from.
type gatherBaseline struct {
	DataCalls *float64 `json:"dataCalls"`
	Tokens    *float64 `json:"tokens,omitempty"`
}

type gatherStats struct {
	Runs        int             `json:"runs"`
	Bad         int             `json:"bad"`
	TrialFails  int             `json:"trialFails"`
	NeedScript  bool            `json:"needScript,omitempty"`
	ScriptFails int             `json:"scriptFails,omitempty"`
	Recent      []gatherRunStat `json:"recent,omitempty"`
	LearnUsage  map[string]any  `json:"learnUsage,omitempty"`
}

type gatherRunStat struct {
	Run       string `json:"run"`
	Status    string `json:"status"`
	DataCalls int    `json:"dataCalls"`
	Compute   int    `json:"compute,omitempty"`
	Planned   int    `json:"planned"`
	Failed    int    `json:"failed"`
	Tokens    int64  `json:"tokens,omitempty"`
}

func (a *API) gatherRowFor(ctx context.Context, workflowID string) (*gatherRow, error) {
	var r gatherRow
	var hash, lastErr *string
	var stats []byte
	err := a.DB.QueryRow(ctx, `select enabled, status, source_hash, plan, coalesce(script, ''), attempts, last_error,
		(baseline->>'dataCalls')::float8, (baseline->>'tokens')::float8, stats, updated_at < now() - make_interval(secs => $2)
		from workflow_gather where workflow_id::text = $1`, workflowID, gatherRetryAfter.Seconds()).
		Scan(&r.Enabled, &r.Status, &hash, &r.Plan, &r.Script, &r.Attempts, &lastErr, &r.Baseline, &r.BaseTokens, &stats, &r.Stale)
	if err != nil {
		return nil, noRows(err)
	}
	r.SourceHash, r.LastError = deref(hash), deref(lastErr)
	_ = json.Unmarshal(stats, &r.Stats)
	return &r, nil
}

// gatherPlanFor gives the plan that a run of wf uses, or nil, and the
// plan's computing script when it has one.
func (a *API) gatherPlanFor(ctx context.Context, wf workflowRecord) (*gatherPlan, string) {
	plan, row := a.gatherPlanRow(ctx, wf)
	if plan == nil {
		return nil, ""
	}
	return plan, row.Script
}

func (a *API) gatherPlanRow(ctx context.Context, wf workflowRecord) (*gatherPlan, *gatherRow) {
	plan := a.gatherPlanOnly(ctx, wf)
	if plan == nil {
		return nil, nil
	}
	row, err := a.gatherRowFor(ctx, wf.ID)
	if err != nil || row == nil {
		return nil, nil
	}
	return plan, row
}

func (a *API) gatherPlanOnly(ctx context.Context, wf workflowRecord) *gatherPlan {
	if a.DB == nil || !gatherOn() {
		return nil
	}
	row, err := a.gatherRowFor(ctx, wf.ID)
	if err != nil {
		log.Printf("[gather] workflow %s: could not read the plan: %v", wf.ID, err)
		return nil
	}
	if row == nil || !row.Enabled || (row.Status != "trial" && row.Status != "active") || row.SourceHash != gatherHash(wf) {
		return nil
	}
	v, err := jsParse(row.Plan)
	if err != nil {
		return nil
	}
	plan, err := parseGatherPlan(v)
	if err != nil {
		log.Printf("[gather] workflow %s: the stored plan is not valid: %v", wf.ID, err)
		return nil
	}
	return &plan
}

type tracedCall struct {
	Name, Error, Result string
	Input               any
	Learned, Failed     bool
	Script              bool
}

type tracedRun struct {
	WorkflowRunID, RunID, Status, TriggerKind, Error string
	Started                                          time.Time
	Tokens                                           float64
	Payload                                          any
	Calls                                            []tracedCall
	Outputs                                          []string
}

// resultText is the text of a tool result as a plan reads it.
func resultText(v any) string {
	switch x := v.(type) {
	case nil, jsUndefined:
		return ""
	case string:
		return gatherCompact(x)
	case *jsObj:
		if content := jsArray(jsGet(x, "content")); len(content) > 0 {
			var texts []string
			for _, item := range content {
				if s, ok := item.(string); ok {
					texts = append(texts, s)
				} else if s, ok := jsGet(item, "text").(string); ok {
					texts = append(texts, s)
				}
			}
			if len(texts) > 0 {
				return gatherCompact(strings.Join(texts, "\n"))
			}
		}
	}
	return jsStringify(v, false)
}

// gatherCompact gives JSON text with no layout spaces, and other text as it is.
func gatherCompact(text string) string {
	if v, err := jsParse([]byte(text)); err == nil {
		switch v.(type) {
		case *jsObj, []any:
			return jsStringify(v, false)
		}
	}
	return text
}

func (a *API) traceRunCalls(ctx context.Context, runID string) ([]tracedCall, error) {
	rows, err := a.DB.Query(ctx, `select payload from work_run_event where run_id::text = $1 and kind in ('tool_start', 'tool_end') order by id`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var calls []tracedCall
	open := map[string]int{}
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		event, err := jsParse(raw)
		if err != nil {
			continue
		}
		id, _ := jsGet(event, "id").(string)
		if jsGet(event, "type") == "tool_start" {
			name, _ := jsGet(event, "name").(string)
			open[id] = len(calls)
			calls = append(calls, tracedCall{Name: name, Input: jsGet(event, "input"), Learned: jsGet(event, "learned") == true,
				Script: jsGet(event, "script") == true})
			continue
		}
		i, ok := open[id]
		if !ok {
			continue
		}
		delete(open, id)
		c := &calls[i]
		c.Result = resultText(jsGet(event, "result"))
		c.Error, _ = jsGet(event, "error").(string)
		c.Failed = jsGet(event, "failed") == true || c.Error != ""
	}
	return calls, rows.Err()
}

func (a *API) recentTracedRuns(ctx context.Context, workflowID string, limit int) ([]tracedRun, error) {
	rows, err := a.DB.Query(ctx, `select id::text, work_run_id::text, status, trigger_kind, coalesce(error, ''), created_at, trigger_payload,
		coalesce((telemetry_summary->'usage'->>'totalTokens')::float8, 0)
		from workflow_run where workflow_id::text = $1 and status in ('completed', 'failed') and work_run_id is not null
		and created_at > now() - make_interval(secs => $3) order by created_at desc limit $2`, workflowID, limit*4, gatherWindow.Seconds())
	if err != nil {
		return nil, err
	}
	var runs []tracedRun
	for rows.Next() {
		var r tracedRun
		var payload []byte
		if err := rows.Scan(&r.WorkflowRunID, &r.RunID, &r.Status, &r.TriggerKind, &r.Error, &r.Started, &payload, &r.Tokens); err != nil {
			rows.Close()
			return nil, err
		}
		if len(payload) > 0 {
			r.Payload, _ = jsParse(payload)
		}
		runs = append(runs, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	all := runs
	runs = nil
	for _, r := range all {
		if len(runs) == limit {
			break
		}
		if r.Calls, err = a.traceRunCalls(ctx, r.RunID); err != nil {
			return nil, err
		}
		if len(r.Calls) > 0 {
			runs = append(runs, r)
		}
	}
	for i := range runs {
		out, err := a.DB.Query(ctx, `select coalesce(title, ''), coalesce(body, '') from workflow_output where workflow_run_id::text = $1
			order by created_at limit 3`, runs[i].WorkflowRunID)
		if err != nil {
			return nil, err
		}
		for out.Next() {
			var title, body string
			if err := out.Scan(&title, &body); err != nil {
				out.Close()
				return nil, err
			}
			runs[i].Outputs = append(runs[i].Outputs, jsTrim(title+"\n"+body))
		}
		out.Close()
		if err := out.Err(); err != nil {
			return nil, err
		}
	}
	return runs, nil
}

// gatherMaxAssumptions caps the assumptions that one learned plan proposes.
const gatherMaxAssumptions = 4

// parseAssumptions reads the plan reply's assumptions: plain sentences about
// what the data means.
func parseAssumptions(v any) ([]string, error) {
	raw, present := v.(*jsObj).vals["assumptions"]
	if !present || raw == nil {
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, errors.New("assumptions must be a list of sentences")
	}
	if len(list) > gatherMaxAssumptions {
		return nil, errors.New("list at most " + strconv.Itoa(gatherMaxAssumptions) + " assumptions")
	}
	var out []string
	for _, item := range list {
		text, ok := item.(string)
		text = strings.Join(strings.Fields(text), " ")
		if !ok || utf8.RuneCountInString(text) < 15 || utf8.RuneCountInString(text) > 500 {
			return nil, errors.New("each assumption must be one sentence of 15 to 500 characters")
		}
		out = append(out, text)
	}
	return out, nil
}

// teamRules gives the texts of the team's global memories, which the learner
// takes as known.
func (a *API) teamRules(ctx context.Context, orgID string) []string {
	all, err := a.collectMemories(ctx, a.DB, `select `+memoryColumns+` from work_memory
		where org_id = $1 and scope = 'global' and user_id is null and archived_at is null
		order by pinned desc, updated_at desc limit 30`, orgID)
	if err != nil {
		log.Printf("[gather] org %s: could not read the team memories: %v", orgID, err)
		return nil
	}
	var out []string
	for _, m := range keptIntact(all) {
		out = append(out, m.Text)
	}
	return out
}

func sameSentence(a, b string) bool {
	norm := func(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
	return norm(a) == norm(b)
}

// knownAssumption is a statement about the data that the team has seen: a
// team rule, or a proposal that waits or was rejected.
type knownAssumption struct {
	Text, Review, ProposalID string
}

// resolvedAssumption is one assumption of a learned plan. ProposalID names
// the proposal that already holds it; an empty ProposalID with New set
// means a proposal is still to be made.
type resolvedAssumption struct {
	Text, ProposalID string
	New              bool
}

const gatherKnownMax = 40

func (a *API) knownAssumptions(ctx context.Context, orgID string) ([]knownAssumption, error) {
	var known []knownAssumption
	for _, text := range a.teamRules(ctx, orgID) {
		known = append(known, knownAssumption{Text: text, Review: "rule"})
	}
	rows, err := a.DB.Query(ctx, `select id::text, status, after->>'text' from team_item_proposal
		where org_id = $1 and kind = 'memory' and status in ('pending', 'rejected') and after->>'text' is not null
		order by created_at desc limit $2`, orgID, gatherKnownMax)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k knownAssumption
		if err := rows.Scan(&k.ProposalID, &k.Review, &k.Text); err != nil {
			return nil, err
		}
		known = append(known, k)
	}
	return known[:min(len(known), gatherKnownMax)], rows.Err()
}

var gatherMatchInstruction = "Decide whether a new statement about the meaning of business data states the same fact as one of the known " +
	"statements. Wording, word order and the names in brackets may differ. Pick the known statement only when both would be " +
	"confirmed or rejected together; pick none when the new statement adds, narrows or changes a fact."

// matchAssumption gives the known statement that states the same fact as
// text, or -1. An exact match needs no model; otherwise the Decisions task
// answers on the route that the admin set for it.
func (a *API) matchAssumption(ctx context.Context, orgID, text string, known []knownAssumption) int {
	for i, k := range known {
		if sameSentence(k.Text, text) {
			return i
		}
	}
	if len(known) == 0 {
		return -1
	}
	labels := []string{"none"}
	lines := make([]string, len(known))
	for i, k := range known {
		label := "k" + strconv.Itoa(i+1)
		labels = append(labels, label)
		lines[i] = label + ": " + k.Text
	}
	program := llm.Program{Instruction: gatherMatchInstruction,
		Signature: `statement:string "the new statement", known:string "the known statements, one per line, each after its label" -> ` +
			`match:class "` + strings.Join(labels, ", ") + `" "the label of the known statement with the same fact, or none"`}
	decide := a.gatherDecide
	if decide == nil {
		decide = a.hostCalls().Decide
	}
	res, err := decide(ctx, orgID, program, map[string]any{"statement": text, "known": strings.Join(lines, "\n")})
	if err != nil {
		log.Printf("[gather] org %s: the duplicate check did not answer; the assumption is proposed: %v", orgID, err)
		return -1
	}
	label, _ := res.Outputs["match"].(string)
	if n, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(label), "k")); err == nil && n >= 1 && n <= len(known) {
		return n - 1
	}
	return -1
}

// resolveAssumptions links each assumption of a plan to what the team knows.
// A plan that rests on a rejected assumption is refused, so the learner
// finds another method.
func (a *API) resolveAssumptions(ctx context.Context, orgID string, assumptions []string) ([]resolvedAssumption, error) {
	if len(assumptions) == 0 {
		return nil, nil
	}
	known, err := a.knownAssumptions(ctx, orgID)
	if err != nil {
		log.Printf("[gather] org %s: could not read the known assumptions: %v", orgID, err)
	}
	var out []resolvedAssumption
	for _, text := range assumptions {
		i := a.matchAssumption(ctx, orgID, text, known)
		switch {
		case i < 0:
			out = append(out, resolvedAssumption{Text: text, New: true})
			known = append(known, knownAssumption{Text: text, Review: "new"})
		case known[i].Review == "rejected":
			return nil, errors.New("an admin rejected this assumption, so it is wrong: \"" + known[i].Text +
				"\". The plan states it again as \"" + text + "\". Learn a plan that does not rest on it.")
		case known[i].Review == "pending":
			out = append(out, resolvedAssumption{Text: known[i].Text, ProposalID: known[i].ProposalID})
		}
	}
	return out, nil
}

// proposeAssumptions puts each new assumption of a plan to the admins as a
// team memory, and records on the plan the proposals that it rests on.
func (a *API) proposeAssumptions(ctx context.Context, wf workflowRecord, assumptions []resolvedAssumption) {
	records := []any{}
	proposed := 0
	for _, item := range assumptions {
		if item.New {
			id, err := a.proposeTeamItem(ctx, wf.OrgID, "memory", "new", nil,
				memoryProposal{Kind: "business_rule", Text: item.Text, Scope: "global", Pinned: true}, "", nil, nil)
			if err != nil {
				log.Printf("[gather] workflow %s: could not propose an assumption: %v", wf.ID, err)
				continue
			}
			item.ProposalID = id
			proposed++
		}
		records = append(records, jsObjOf("text", item.Text, "proposalId", item.ProposalID))
	}
	if _, err := a.DB.Exec(ctx, `update workflow_gather set assumptions = $2::jsonb where workflow_id::text = $1`, wf.ID, jsStringify(records, false)); err != nil {
		log.Printf("[gather] workflow %s: could not store the assumptions: %v", wf.ID, err)
	}
	if proposed > 0 {
		log.Printf("[gather] workflow %s: %d assumption(s) proposed to the admins", wf.ID, proposed)
	}
}

// assumptionRejected rejects each plan that rests on a rejected assumption.
// The next learning gets the rejection as the reason.
func (a *API) assumptionRejected(ctx context.Context, orgID, proposalID string) {
	tag, err := a.DB.Exec(ctx, `update workflow_gather g set status = 'rejected', script = null, stats = '{}'::jsonb, attempts = 0,
		last_error = 'An admin rejected an assumption of this plan: "' || x.text || '". The assumption is wrong. Learn a plan that does not rest on it.',
		learning_started_at = null, updated_at = now()
		from (select w.workflow_id, e->>'text' as text from workflow_gather w, jsonb_array_elements(w.assumptions) e
			where w.org_id = $1 and e->>'proposalId' = $2) x
		where g.workflow_id = x.workflow_id`, orgID, proposalID)
	if err != nil {
		log.Printf("[gather] could not reject the plans of assumption %s: %v", proposalID, err)
		return
	}
	if n := tag.RowsAffected(); n > 0 {
		log.Printf("[gather] an admin rejected assumption %s; %d plan(s) rejected", proposalID, n)
	}
}

// gatherShellTools run a command for the agent. An agent with a terminal
// reads its data from scripts there.
var gatherShellTools = []string{"terminal", "execute"}

// exploringCall is true for a call that looks for data: a read call, or a
// command in the terminal.
func exploringCall(name string) bool {
	return gatherToolKind(name) != "" || containsString(gatherShellTools, toolFamily(name))
}

// dataCalls counts the calls for data that the agent made itself.
func dataCalls(calls []tracedCall) int {
	n := 0
	for _, c := range calls {
		if !c.Learned && exploringCall(c.Name) {
			n++
		}
	}
	return n
}

// computeCalls counts the agent's own terminal commands that read no data:
// the agent computes with them.
func computeCalls(calls []tracedCall) int {
	n := 0
	for _, c := range calls {
		if c.Learned || !containsString(gatherShellTools, toolFamily(c.Name)) {
			continue
		}
		if text := jsStringify(c.Input, false); !strings.Contains(text, "neko_data") && !strings.Contains(text, "neko-query") {
			n++
		}
	}
	return n
}

func gatherMedian(values []int) float64 {
	if len(values) == 0 {
		return 0
	}
	s := slices.Clone(values)
	slices.Sort(s)
	if len(s)%2 == 1 {
		return float64(s[len(s)/2])
	}
	return float64(s[len(s)/2-1]+s[len(s)/2]) / 2
}

// afterWorkflowRun judges the plan that the run used and starts the learning
// when the workflow is ready for it.
func (a *API) afterWorkflowRun(ctx context.Context, wf workflowRecord, workflowRunID, runID string) {
	if a.DB == nil || !gatherOn() {
		return
	}
	if err := a.gatherAfterRun(ctx, wf, workflowRunID, runID); err != nil {
		log.Printf("[gather] workflow %s: %v", wf.ID, err)
	}
}

func (a *API) gatherAfterRun(ctx context.Context, wf workflowRecord, workflowRunID, runID string) error {
	if _, err := a.DB.Exec(ctx, `insert into workflow_gather (workflow_id, org_id) values ($1::uuid, $2) on conflict do nothing`, wf.ID, wf.OrgID); err != nil {
		return err
	}
	row, err := a.gatherRowFor(ctx, wf.ID)
	if err != nil || row == nil || !row.Enabled {
		return err
	}
	hash := gatherHash(wf)
	if row.SourceHash != "" && row.SourceHash != hash {
		if _, err := a.DB.Exec(ctx, `update workflow_gather set status = 'none', plan = null, source_hash = null, attempts = 0, last_error = null,
			baseline = null, stats = '{}'::jsonb, updated_at = now() where workflow_id::text = $1`, wf.ID); err != nil {
			return err
		}
		row = &gatherRow{Enabled: true, Status: "none"}
	}
	var status string
	var tokens float64
	if err := noRows(a.DB.QueryRow(ctx, `select status, coalesce((telemetry_summary->'usage'->>'totalTokens')::float8, 0)
		from workflow_run where id::text = $1`, workflowRunID).Scan(&status, &tokens)); err != nil {
		return err
	}
	calls, err := a.traceRunCalls(ctx, runID)
	if err != nil {
		return err
	}
	if row.Status == "trial" || row.Status == "active" {
		terminal, _ := a.orgTerminal(ctx, wf.OrgID)
		if a.gatherScriptRun != nil {
			terminal = true
		}
		if err := a.judgeGather(ctx, wf.ID, row, runID, status, calls, tokens, terminal); err != nil {
			return err
		}
		if row, err = a.gatherRowFor(ctx, wf.ID); err != nil || row == nil {
			return err
		}
	}
	return a.maybeLearnGather(ctx, wf, row, hash)
}

// judgeGather applies one run to the plan. A trial plan becomes active when
// its calls succeed, the run completes, the agent makes fewer calls for data
// than before and the run uses no more of the model than before. A plan is
// rejected when it fails.
func (a *API) judgeGather(ctx context.Context, workflowID string, row *gatherRow, runID, status string, calls []tracedCall, tokens float64, terminal bool) error {
	planned, own, failed, scriptError := 0, 0, []string{}, ""
	for _, c := range calls {
		switch {
		case !c.Learned:
			own++
		case c.Script:
			if c.Failed {
				scriptError = jsSlice(orDefault(c.Error, "the script failed"), 600)
			}
		default:
			planned++
			if c.Failed {
				failed = append(failed, jsSlice(orDefault(c.Error, "the call failed"), 300))
			}
		}
	}
	if planned == 0 {
		return nil
	}
	if status != "completed" && len(failed) == 0 && own == 0 {
		// The agent made no call of its own, so the model did not work on
		// the plan's data. The run says nothing about the plan.
		return nil
	}
	st := row.Stats
	if scriptError != "" {
		// The plan stays. The script goes, and one more script is learned.
		st.ScriptFails++
		st.NeedScript = st.ScriptFails < gatherScriptTries
		stats, _ := json.Marshal(st)
		log.Printf("[gather] workflow %s run %s: the script failed and is removed", workflowID, runID)
		_, err := a.DB.Exec(ctx, `update workflow_gather set script = null, stats = $2::jsonb, last_error = $3, updated_at = now()
			where workflow_id::text = $1`, workflowID, string(stats), "the script failed in a run: "+scriptError)
		return err
	}
	agent, compute := dataCalls(calls), computeCalls(calls)
	st.Runs++
	st.Recent = append(st.Recent, gatherRunStat{Run: runID, Status: status, DataCalls: agent, Compute: compute, Planned: planned, Failed: len(failed), Tokens: int64(tokens)})
	if len(st.Recent) > 5 {
		st.Recent = st.Recent[len(st.Recent)-5:]
	}
	good := status == "completed" && len(failed) == 0
	if good && row.Script == "" && terminal && compute >= gatherExtraCalls && agent-compute <= 1 && st.ScriptFails < gatherScriptTries {
		// The plan brought the data: the agent read almost nothing more. Its
		// calls were computing, which a script can fix.
		st.NeedScript = true
		stats, _ := json.Marshal(st)
		log.Printf("[gather] workflow %s run %s: the plan holds and the agent computed in %d commands; a script is next", workflowID, runID, compute)
		_, err := a.DB.Exec(ctx, `update workflow_gather set stats = $2::jsonb, updated_at = now() where workflow_id::text = $1`, workflowID, string(stats))
		return err
	}
	fewer := row.Baseline == nil || float64(agent) < *row.Baseline
	costly := row.BaseTokens != nil && *row.BaseTokens > 0 && tokens > *row.BaseTokens
	next, reason := row.Status, ""
	switch {
	case len(failed) > 0:
		reason = "in a run, " + strconv.Itoa(len(failed)) + " of the plan's calls failed: " + strings.Join(failed, "; ")
	case status != "completed":
		reason = "a run with the plan ended as " + status
	case costly:
		reason = "a run with the plan used more of the model than the earlier runs (" + jsNumberText(tokens) + " tokens against " +
			jsNumberText(*row.BaseTokens) + "). Return less data: aggregate in the query, select fewer fields and set limits"
	case !fewer:
		reason = "with the plan, the agent still made " + strconv.Itoa(agent) + " calls for data; the earlier runs made " + jsNumberText(*row.Baseline)
	}
	if row.Status == "trial" {
		switch {
		case good && fewer && !costly:
			next, st.TrialFails = "active", 0
		default:
			st.TrialFails++
			if len(failed) > 0 || st.TrialFails >= 2 {
				next = "rejected"
			}
		}
	} else if good && !costly {
		st.Bad = 0
	} else if st.Bad++; st.Bad >= 2 {
		next = "rejected"
	}
	stats, _ := json.Marshal(st)
	var lastErr *string
	if next == "rejected" {
		lastErr = &reason
	}
	log.Printf("[gather] workflow %s run %s: plan %s -> %s (planned=%d failed=%d agentReadCalls=%d)", workflowID, runID, row.Status, next, planned, len(failed), agent)
	_, err := a.DB.Exec(ctx, `update workflow_gather set status = $2, stats = $3::jsonb, last_error = coalesce($4, last_error),
		script = case when $2 = 'rejected' then null else script end, updated_at = now()
		where workflow_id::text = $1`, workflowID, next, string(stats), lastErr)
	return err
}

func (a *API) maybeLearnGather(ctx context.Context, wf workflowRecord, row *gatherRow, hash string) error {
	if row.Stats.NeedScript && (row.Status == "trial" || row.Status == "active") && len(row.Plan) > 0 {
		ok, err := a.claimGatherLease(ctx, wf.ID)
		if err != nil || !ok {
			return err
		}
		learn := a.gatherLearnScript
		if learn == nil {
			learn = a.learnGatherScript
		}
		bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), gatherLearnTimeout)
		go func() {
			defer cancel()
			learn(bg, wf)
		}()
		return nil
	}
	feedback := ""
	switch row.Status {
	case "none":
	case "rejected":
		if row.Attempts >= gatherMaxAttempts {
			if !row.Stale {
				return nil
			}
			if _, err := a.DB.Exec(ctx, `update workflow_gather set attempts = 0, updated_at = now() where workflow_id::text = $1`, wf.ID); err != nil {
				return err
			}
		}
		if row.LastError != "" {
			feedback = "The plan before this one was rejected: " + row.LastError
			if len(row.Plan) > 0 {
				feedback += "\nThat plan was:\n" + string(row.Plan)
			}
		}
	case "active":
		recent := row.Stats.Recent
		if row.Attempts >= gatherMaxAttempts || len(recent) < 3 {
			return nil
		}
		for _, r := range recent[len(recent)-3:] {
			if r.DataCalls < gatherExtraCalls {
				return nil
			}
		}
		feedback = "A plan is in use, and the agent still makes read calls after it. Write a plan that also covers those calls. The plan in use is:\n" + string(row.Plan)
	default:
		return nil
	}
	// The model reads the latest runs. The baseline comes from the latest
	// runs that had no plan, which can be older.
	history, err := a.recentTracedRuns(ctx, wf.ID, gatherBaselineRuns)
	if err != nil || len(history) < gatherMinRuns {
		return err
	}
	runs := history[:min(gatherLearnRuns, len(history))]
	var all, own []int
	var ownTokens []float64
	for i, r := range history {
		n, learned := 0, false
		for _, c := range r.Calls {
			if exploringCall(c.Name) {
				n++
			}
			learned = learned || c.Learned
		}
		if i < len(runs) {
			all = append(all, n)
		}
		if !learned && len(own) < gatherLearnRuns {
			own = append(own, n)
			if r.Tokens > 0 {
				ownTokens = append(ownTokens, r.Tokens)
			}
		}
	}
	if gatherMedian(all) < gatherMinDataCalls {
		return nil
	}
	baseline, baseTokens := row.Baseline, row.BaseTokens
	if len(own) > 0 {
		m := gatherMedian(own)
		baseline = &m
	}
	if len(ownTokens) > 0 {
		slices.Sort(ownTokens)
		m := ownTokens[len(ownTokens)/2]
		baseTokens = &m
	}
	if ok, err := a.claimGatherLease(ctx, wf.ID); err != nil || !ok {
		return err
	}
	learn := a.gatherLearn
	if learn == nil {
		learn = a.learnGather
	}
	bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), gatherLearnTimeout)
	go func() {
		defer cancel()
		learn(bg, wf, hash, runs, gatherBaseline{DataCalls: baseline, Tokens: baseTokens}, feedback)
	}()
	return nil
}

// claimGatherLease takes the workflow's learning lease. One learning runs at
// a time, and a learning that did not finish delays the next one.
func (a *API) claimGatherLease(ctx context.Context, workflowID string) (bool, error) {
	tag, err := a.DB.Exec(ctx, `update workflow_gather set learning_started_at = now() where workflow_id::text = $1
		and (learning_started_at is null or learning_started_at < now() - make_interval(secs => $2))`, workflowID, gatherLease.Seconds())
	return err == nil && tag.RowsAffected() > 0, err
}

// learnGather asks the model for a plan, checks it with a real run of its
// calls, and stores it as a trial. A plan that fails the check goes back to
// the model with the reason.
func (a *API) learnGather(ctx context.Context, wf workflowRecord, hash string, runs []tracedRun, baseline gatherBaseline, feedback string) {
	jobID := randomUUID()
	var plan gatherPlan
	var assumptions []resolvedAssumption
	var refused error
	usage := map[string]float64{}
	var input any
	if len(runs) > 0 {
		input = runs[0].Payload
	}
	check := func(text string) (err error) {
		defer func() { refused = err }()
		v, err := parseAgentJSON(text)
		if err != nil {
			return err
		}
		p, err := parseGatherPlan(v)
		if err != nil {
			return err
		}
		out, err := a.checkGatherPlan(ctx, wf, jobID, p, input)
		if err != nil {
			return err
		}
		if f := out.failures(); len(f) > 0 {
			return errors.New("the plan failed its check run:\n" + strings.Join(f, "\n"))
		}
		if paged := pagedCalls(p, out); len(paged) > 0 {
			return errors.New("these calls returned a page and not all rows:\n" + strings.Join(paged, "\n") + "\n" + pagedAdvice)
		}
		stated, err := parseAssumptions(v)
		if err != nil {
			return err
		}
		if assumptions, err = a.resolveAssumptions(ctx, wf.OrgID, stated); err != nil {
			return err
		}
		plan = p
		return nil
	}
	log.Printf("[gather] workflow %s: learning a plan from %d runs", wf.ID, len(runs))
	ask := a.gatherAsk
	if ask == nil {
		ask = a.runAgentJob
	}
	_, err := ask(ctx, agentJob{OrgID: wf.OrgID, RunID: jobID, Label: "gather", Prompt: buildGatherPrompt(wf, runs, feedback, a.teamRules(ctx, wf.OrgID)),
		GraphjinRead: true, TimeoutMs: agentLimitsFor("chat").TimeoutMs, MaxAttempts: gatherMaxAttempts, Validate: check,
		OnEvent: func(_ int, event any) {
			if jsGet(event, "type") != "usage" || jsGet(event, "source") != "outer" {
				return
			}
			for _, k := range usageNumbers {
				if n, ok := jsGet(jsGet(event, "usage"), k).(float64); ok {
					usage[k] += n
				}
			}
		}})
	done := context.WithoutCancel(ctx)
	used := map[string]any{}
	for k, v := range usage {
		used[k] = v
	}
	stats, _ := json.Marshal(gatherStats{LearnUsage: used})
	if err != nil && refused == nil {
		// The model or the source did not answer. The plan state stays, and
		// the lease delays the next try.
		log.Printf("[gather] workflow %s: the learning did not finish: %v", wf.ID, err)
		if _, derr := a.DB.Exec(done, `update workflow_gather set last_error = $2, updated_at = now() where workflow_id::text = $1`,
			wf.ID, jsSlice(err.Error(), 2000)); derr != nil {
			log.Printf("[gather] workflow %s: could not store the failure: %v", wf.ID, derr)
		}
		return
	}
	if err != nil {
		log.Printf("[gather] workflow %s: no plan: %v", wf.ID, err)
		if _, derr := a.DB.Exec(done, `update workflow_gather set attempts = attempts + 1, last_error = $2, source_hash = $3,
			status = case when status = 'active' then 'active' else 'rejected' end, learning_started_at = null, updated_at = now()
			where workflow_id::text = $1`, wf.ID, jsSlice(err.Error(), 2000), hash); derr != nil {
			log.Printf("[gather] workflow %s: could not store the failure: %v", wf.ID, derr)
		}
		return
	}
	var base any
	if baseline.DataCalls != nil {
		raw, _ := json.Marshal(baseline)
		base = string(raw)
	}
	log.Printf("[gather] workflow %s: plan with %d calls stored for trial", wf.ID, len(plan.Calls))
	if _, derr := a.DB.Exec(done, `update workflow_gather set plan = $2::jsonb, script = null, status = 'trial', source_hash = $3, baseline = $4::jsonb,
		attempts = attempts + 1, last_error = null, stats = $5::jsonb, learned_at = now(), learning_started_at = null, updated_at = now()
		where workflow_id::text = $1`, wf.ID, jsStringify(plan.js(), false), hash, base, string(stats)); derr != nil {
		log.Printf("[gather] workflow %s: could not store the plan: %v", wf.ID, derr)
	}
	a.proposeAssumptions(done, wf, assumptions)
}

// checkGatherPlan runs the plan's calls once with the read tools of a job.
func (a *API) checkGatherPlan(ctx context.Context, wf workflowRecord, jobID string, plan gatherPlan, input any) (gatherOutcome, error) {
	b := turnBinding{OrgID: wf.OrgID, ThreadID: jobID, RunID: jobID, Kind: "agent-job", MemoryReadOnly: true}
	var be toolBackend = a.runTools(b)
	switch {
	case a.gatherTools != nil:
		be = a.gatherTools(b)
	case a.jobTools != nil:
		be = a.jobTools(b)
	}
	tools, err := turnTools(b, be, []string{"neko_graphjin", "neko_memory"})
	if err != nil {
		return gatherOutcome{}, err
	}
	if len(wf.NetworkHosts) > 0 {
		if tools.webFetch, err = webFetchTool(wf.NetworkHosts, wf.OrgID, jobID); err != nil {
			return gatherOutcome{}, err
		}
	}
	return runGatherPlan(ctx, plan, gatherRun{Call: gatherCallerFor(b, be, tools), Now: time.Now(), Input: input}), nil
}

func buildGatherPrompt(wf workflowRecord, runs []tracedRun, feedback string, rules []string) string {
	steps, _ := jsParse(wf.Steps)
	var stepLines []string
	for i, s := range jsArray(steps) {
		stepLines = append(stepLines, "  "+strconv.Itoa(i+1)+". "+jsTemplate(jsProp(s, "description")))
	}
	var blocks []string
	for i, r := range runs {
		lines := []string{`<run number="` + strconv.Itoa(i+1) + `" started="` + jsTime(r.Started) + `" trigger="` + r.TriggerKind + `" status="` + r.Status + `">`}
		if r.Error != "" {
			lines = append(lines, "error: "+jsSlice(r.Error, 500))
		}
		if r.Payload != nil {
			lines = append(lines, "trigger_input: "+jsSlice(jsStringify(r.Payload, false), gatherTraceInput))
		}
		for n, c := range r.Calls {
			status := "ok"
			if c.Failed {
				status = "failed"
			}
			head := `<call number="` + strconv.Itoa(n+1) + `" tool="` + c.Name + `" status="` + status + `"`
			if c.Learned {
				head += ` from_plan="true"`
			}
			lines = append(lines, head+">", "input: "+jsSlice(jsStringify(c.Input, false), gatherTraceInput))
			if c.Failed {
				lines = append(lines, "error: "+jsSlice(orDefault(c.Error, c.Result), 600))
			} else if exploringCall(c.Name) {
				lines = append(lines, "result: "+jsSlice(c.Result, gatherTraceResult))
			}
			lines = append(lines, "</call>")
		}
		for _, o := range r.Outputs {
			lines = append(lines, "<output>", jsSlice(o, gatherTraceOutput), "</output>")
		}
		blocks = append(blocks, strings.Join(append(lines, "</run>"), "\n"))
	}
	tools := "the GraphJin tools (names that start with mcp_neko_graphjin_) and mcp_neko_memory_search"
	if len(wf.NetworkHosts) > 0 {
		tools += ", and web_fetch for these hosts: " + strings.Join(wf.NetworkHosts, ", ")
	}
	if feedback != "" {
		feedback = "\n<earlier_plan>\n" + feedback + "\n</earlier_plan>\n"
	}
	known := "(none)"
	if len(rules) > 0 {
		known = "- " + strings.Join(rules, "\n- ")
	}
	return section("workflow_gather_plan",
		"name", wf.Name,
		"goal", orDefault(jsTrim(wf.Goal), "(none)"),
		"steps", orDefault(strings.Join(stepLines, "\n"), "  (none)"),
		"runs", strings.Join(blocks, "\n"),
		"feedback", feedback,
		"rules", known,
		"maxAssumptions", strconv.Itoa(gatherMaxAssumptions),
		"maxCalls", strconv.Itoa(gatherMaxCalls),
		"tools", tools,
		"expr", "${...}",
		"example", "${latest.data.orders.0.created_at | add:-7d | date}")
}

// workflowGatherGet is GET /api/v1/workflows/{workflowId}/gather: the state
// of the workflow's gather plan and the figures of its recent runs.
func (a *API) workflowGatherGet(w http.ResponseWriter, r *http.Request) {
	act, id, ok := a.visibleWorkflow(w, r)
	if !ok {
		return
	}
	a.sendGather(w, r, act.OrgID, id)
}

// workflowGatherPatch is PATCH /api/v1/workflows/{workflowId}/gather with
// {"enabled": bool}. Off stops the plan and the learning for the workflow.
func (a *API) workflowGatherPatch(w http.ResponseWriter, r *http.Request) {
	act, id, ok := a.visibleWorkflow(w, r)
	if !ok {
		return
	}
	body, _ := readBody(r)
	enabled, has := fieldBool(body, "enabled")
	if !has {
		sendError(w, http.StatusBadRequest, "enabled is required")
		return
	}
	if !isUUID(id) {
		sendError(w, http.StatusNotFound, "workflow not found")
		return
	}
	tag, err := a.DB.Exec(r.Context(), `insert into workflow_gather (workflow_id, org_id, enabled)
		select id, org_id, $3 from workflow_definition where org_id = $1 and id = $2
		on conflict (workflow_id) do update set enabled = excluded.enabled, updated_at = now()`, act.OrgID, id, enabled)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if tag.RowsAffected() == 0 {
		sendError(w, http.StatusNotFound, "workflow not found")
		return
	}
	a.sendGather(w, r, act.OrgID, id)
}

func (a *API) sendGather(w http.ResponseWriter, r *http.Request, orgID, id string) {
	out := obj("installOn", gatherOn(), "enabled", true, "status", "none", "learning", false, "calls", []any{}, "assumptions", []any{}, "hasScript", false, "attempts", 0.0,
		"lastError", nil, "learnedAt", nil, "baselineReadCalls", nil, "recentRuns", []any{}, "learnUsage", nil)
	var known bool
	if isUUID(id) {
		if err := a.DB.QueryRow(r.Context(), `select exists (select 1 from workflow_definition where org_id = $1 and id = $2)`, orgID, id).Scan(&known); err != nil {
			a.fail(w, r, err)
			return
		}
	}
	if !known {
		sendError(w, http.StatusNotFound, "workflow not found")
		return
	}
	var enabled, learning bool
	var status string
	var plan, stats []byte
	var attempts int
	var lastErr *string
	var learned *time.Time
	var baseline *float64
	var hasScript bool
	err := a.DB.QueryRow(r.Context(), `select enabled, status, plan, attempts, last_error, learned_at, (baseline->>'dataCalls')::float8, stats,
		learning_started_at is not null and learning_started_at > now() - make_interval(secs => $2), script is not null
		from workflow_gather where workflow_id = $1`, id, gatherLease.Seconds()).
		Scan(&enabled, &status, &plan, &attempts, &lastErr, &learned, &baseline, &stats, &learning, &hasScript)
	if err := noRows(err); err != nil {
		a.fail(w, r, err)
		return
	}
	if err == nil {
		out.set("enabled", enabled)
		out.set("status", status)
		out.set("learning", learning)
		out.set("hasScript", hasScript)
		out.set("attempts", float64(attempts))
		if lastErr != nil {
			out.set("lastError", *lastErr)
		}
		out.set("learnedAt", jsTimeOrNil(learned))
		if baseline != nil {
			out.set("baselineReadCalls", *baseline)
		}
		if v, err := jsParse(plan); err == nil {
			out.set("calls", jsArray(jsGet(v, "calls")))
		}
		list := []any{}
		rows, err := a.DB.Query(r.Context(), `select e->>'text', coalesce(p.status, 'pending')
			from workflow_gather g cross join jsonb_array_elements(g.assumptions) e
			left join team_item_proposal p on p.id::text = e->>'proposalId'
			where g.workflow_id = $1`, id)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		for rows.Next() {
			var text, review string
			if err := rows.Scan(&text, &review); err != nil {
				rows.Close()
				a.fail(w, r, err)
				return
			}
			list = append(list, jsObjOf("text", text, "review", review))
		}
		rows.Close()
		out.set("assumptions", list)
		if v, err := jsParse(stats); err == nil {
			out.set("recentRuns", jsArray(jsGet(v, "recent")))
			if u := jsGet(v, "learnUsage"); jsTruthy(u) {
				out.set("learnUsage", u)
			}
		}
	}
	sendJSON(w, http.StatusOK, out)
}
