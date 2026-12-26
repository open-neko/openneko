package webfront

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/open-neko/openneko/apps/ax-harness/webfetch"
)

// A gather plan is the list of read calls that OpenNeko learned from the
// earlier runs of a workflow. The calls run before the agent turn, under the
// run's identity, and the agent starts with their results.

const (
	gatherMaxCalls      = 12
	gatherCallTimeout   = 60 * time.Second
	gatherTotalTimeout  = 3 * time.Minute
	gatherResultChars   = 12_000
	gatherTotalChars    = 48_000
	gatherWebFetchEvent = "web_fetch"
	gatherGraphqlFamily = "graphjin_execute_graphql"
	gatherGraphjinPre   = "graphjin_"
)

// PageOK marks a call that takes a short list on purpose, for example the
// latest row. Its result can be a page.
type gatherCall struct {
	ID     string
	Tool   string
	Input  *jsObj
	PageOK bool
}

type gatherPlan struct{ Calls []gatherCall }

var gatherCallID = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

// gatherReadTools are the tools of this server, besides DeepORG and the
// web fetch, that only read.
var gatherReadTools = []string{"memory_search", "files_search", "files_read_text", "files_query_tables"}

// gatherToolKind names how a plan may call tool, or "" when a plan may not.
func gatherToolKind(tool string) string {
	if tool == gatherWebFetchEvent {
		return "web"
	}
	family := toolFamily(tool)
	switch {
	case strings.HasPrefix(family, gatherGraphjinPre):
		return "graphjin"
	case containsString(gatherReadTools, family):
		return "read"
	}
	return ""
}

func parseGatherPlan(v any) (gatherPlan, error) {
	calls := jsArray(jsGet(v, "calls"))
	if len(calls) == 0 {
		return gatherPlan{}, errors.New("the plan has no calls")
	}
	if len(calls) > gatherMaxCalls {
		return gatherPlan{}, fmt.Errorf("the plan has %d calls; the limit is %d", len(calls), gatherMaxCalls)
	}
	var plan gatherPlan
	seen := map[string]bool{"now": true, "input": true}
	for i, entry := range calls {
		id, _ := jsGet(entry, "id").(string)
		tool, _ := jsGet(entry, "tool").(string)
		where := "call " + strconv.Itoa(i+1)
		if !gatherCallID.MatchString(id) {
			return gatherPlan{}, errors.New(where + ": id must be lower-case letters, digits and _, and start with a letter")
		}
		if seen[id] {
			return gatherPlan{}, errors.New(where + ": id " + id + " is used already")
		}
		where = "call " + id
		if gatherToolKind(tool) == "" {
			return gatherPlan{}, errors.New(where + ": a plan cannot call " + strconv.Quote(tool))
		}
		input, _ := jsGet(entry, "input").(*jsObj)
		if input == nil {
			input = &jsObj{}
		}
		if toolFamily(tool) == gatherGraphqlFamily {
			q, _ := jsGet(input, "query").(string)
			if jsTrim(q) == "" {
				return gatherPlan{}, errors.New(where + ": input.query is empty")
			}
			if op := graphqlOperationType(q); op != "query" {
				return gatherPlan{}, errors.New(where + ": the query must be a read query, and this one is a " + op)
			}
		}
		if err := checkGatherRefs(input, seen); err != nil {
			return gatherPlan{}, errors.New(where + ": " + err.Error())
		}
		seen[id] = true
		plan.Calls = append(plan.Calls, gatherCall{ID: id, Tool: tool, Input: input, PageOK: jsGet(entry, "page_ok") == true})
	}
	return plan, nil
}

func (p gatherPlan) js() *jsObj {
	calls := make([]any, len(p.Calls))
	for i, c := range p.Calls {
		calls[i] = jsObjOf("id", c.ID, "tool", c.Tool, "input", c.Input)
		if c.PageOK {
			calls[i].(*jsObj).set("page_ok", true)
		}
	}
	return jsObjOf("calls", calls)
}

var gatherExpr = regexp.MustCompile(`\$\{([^{}]*)\}`)

type gatherRef struct {
	path    []string
	filters [][2]string
}

func parseGatherRef(text string) (gatherRef, error) {
	parts := strings.Split(text, "|")
	var ref gatherRef
	for _, seg := range strings.Split(jsTrim(parts[0]), ".") {
		if seg = jsTrim(seg); seg == "" {
			return ref, errors.New("${" + text + "} has an empty path part")
		}
		ref.path = append(ref.path, seg)
	}
	for _, f := range parts[1:] {
		name, arg, _ := strings.Cut(jsTrim(f), ":")
		name, arg = jsTrim(name), jsTrim(arg)
		if _, ok := gatherFilters[name]; !ok {
			return ref, errors.New("${" + text + "} uses an unknown filter " + strconv.Quote(name))
		}
		ref.filters = append(ref.filters, [2]string{name, arg})
	}
	return ref, nil
}

// checkGatherRefs checks each expression in v: it must parse and start at
// now, input or an earlier call.
func checkGatherRefs(v any, known map[string]bool) error {
	switch x := v.(type) {
	case string:
		for _, m := range gatherExpr.FindAllStringSubmatch(x, -1) {
			ref, err := parseGatherRef(m[1])
			if err != nil {
				return err
			}
			if !known[ref.path[0]] {
				return errors.New("${" + m[1] + "} refers to " + strconv.Quote(ref.path[0]) + ", which is not now, input or an earlier call")
			}
		}
	case []any:
		for _, item := range x {
			if err := checkGatherRefs(item, known); err != nil {
				return err
			}
		}
	case *jsObj:
		if x == nil {
			return nil
		}
		for _, k := range x.keys {
			if err := checkGatherRefs(x.vals[k], known); err != nil {
				return err
			}
		}
	}
	return nil
}

type gatherEnv struct {
	now     time.Time
	input   any
	results map[string]any
	failed  map[string]bool
}

var gatherTimeLayouts = []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05.999999999Z07:00",
	"2006-01-02 15:04:05.999999999", "2006-01-02"}

func gatherTime(v any) (time.Time, error) {
	switch x := v.(type) {
	case time.Time:
		return x, nil
	case string:
		for _, layout := range gatherTimeLayouts {
			if t, err := time.Parse(layout, jsTrim(x)); err == nil {
				return t.UTC(), nil
			}
		}
		return time.Time{}, errors.New(strconv.Quote(jsSlice(x, 40)) + " is not a date")
	}
	return time.Time{}, errors.New("the value is not a date")
}

var gatherSpan = regexp.MustCompile(`^([+-]?\d+)(mo|[mhdwy])$`)

var gatherFilters = map[string]func(v any, arg string) (any, error){
	"date": func(v any, _ string) (any, error) {
		t, err := gatherTime(v)
		return t.Format("2006-01-02"), err
	},
	"datetime": func(v any, _ string) (any, error) {
		t, err := gatherTime(v)
		return t.Format("2006-01-02T15:04:05"), err
	},
	"add": func(v any, arg string) (any, error) {
		t, err := gatherTime(v)
		if err != nil {
			return nil, err
		}
		m := gatherSpan.FindStringSubmatch(arg)
		if m == nil {
			return nil, errors.New("add needs a span such as -7d, 12h, 30m, 2w, -1mo or 1y")
		}
		n, _ := strconv.Atoi(m[1])
		switch m[2] {
		case "m":
			return t.Add(time.Duration(n) * time.Minute), nil
		case "h":
			return t.Add(time.Duration(n) * time.Hour), nil
		case "d":
			return t.AddDate(0, 0, n), nil
		case "w":
			return t.AddDate(0, 0, 7*n), nil
		case "mo":
			return t.AddDate(0, n, 0), nil
		}
		return t.AddDate(n, 0, 0), nil
	},
	"start": func(v any, arg string) (any, error) {
		t, err := gatherTime(v)
		if err != nil {
			return nil, err
		}
		y, mo, d := t.Date()
		switch arg {
		case "day":
			return time.Date(y, mo, d, 0, 0, 0, 0, time.UTC), nil
		case "week":
			back := (int(t.Weekday()) + 6) % 7
			return time.Date(y, mo, d-back, 0, 0, 0, 0, time.UTC), nil
		case "month":
			return time.Date(y, mo, 1, 0, 0, 0, 0, time.UTC), nil
		case "year":
			return time.Date(y, 1, 1, 0, 0, 0, 0, time.UTC), nil
		}
		return nil, errors.New("start needs day, week, month or year")
	},
	"json": func(v any, _ string) (any, error) { return gatherJSON(v), nil },
	"pluck": func(v any, arg string) (any, error) {
		list, ok := v.([]any)
		if !ok || arg == "" {
			return nil, errors.New("pluck needs a list and a field name")
		}
		out := make([]any, 0, len(list))
		for _, item := range list {
			if o, ok := item.(*jsObj); ok && o != nil {
				if val, ok := o.vals[arg]; ok && val != nil {
					out = append(out, val)
				}
			}
		}
		return out, nil
	},
	"limit": func(v any, arg string) (any, error) {
		list, ok := v.([]any)
		n, err := strconv.Atoi(arg)
		if !ok || err != nil || n < 0 {
			return nil, errors.New("limit needs a list and a count")
		}
		return list[:min(n, len(list))], nil
	},
	"join": func(v any, arg string) (any, error) {
		list, ok := v.([]any)
		if !ok {
			return nil, errors.New("join needs a list")
		}
		parts := make([]string, len(list))
		for i, item := range list {
			parts[i] = gatherText(item)
		}
		return strings.Join(parts, orDefault(arg, ",")), nil
	},
}

func gatherJSON(v any) string {
	if t, ok := v.(time.Time); ok {
		v = t.Format(time.RFC3339)
	}
	return jsStringify(v, false)
}

func gatherText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case time.Time:
		return x.Format(time.RFC3339)
	case float64:
		return jsNumberText(x)
	case bool:
		return strconv.FormatBool(x)
	}
	return jsStringify(v, false)
}

func (e gatherEnv) eval(text string) (any, error) {
	ref, err := parseGatherRef(text)
	if err != nil {
		return nil, err
	}
	var v any
	switch root := ref.path[0]; root {
	case "now":
		v = e.now.UTC()
	case "input":
		v = e.input
	default:
		if e.failed[root] {
			return nil, errors.New("call " + root + " did not succeed")
		}
		var ok bool
		if v, ok = e.results[root]; !ok {
			return nil, errors.New("call " + root + " has no result")
		}
	}
	for i, seg := range ref.path[1:] {
		at := strings.Join(ref.path[:i+2], ".")
		switch x := v.(type) {
		case *jsObj:
			val, ok := x.vals[seg]
			if !ok {
				return nil, errors.New(at + " does not exist")
			}
			v = val
		case []any:
			n, err := strconv.Atoi(seg)
			switch {
			case seg == "first":
				n = 0
			case seg == "last":
				n = len(x) - 1
			case err != nil:
				return nil, errors.New(at + ": a list takes a number, first or last")
			}
			if n < 0 || n >= len(x) {
				return nil, errors.New(at + " is outside the list, which has " + strconv.Itoa(len(x)) + " items")
			}
			v = x[n]
		default:
			return nil, errors.New(at + " does not exist")
		}
	}
	for _, f := range ref.filters {
		if v, err = gatherFilters[f[0]](v, f[1]); err != nil {
			return nil, errors.New("${" + text + "}: " + err.Error())
		}
	}
	if v == nil {
		return nil, errors.New("${" + text + "} has no value")
	}
	return v, nil
}

// render gives v with each expression replaced. A string that is one whole
// expression takes the value with its type; inside other text the value
// becomes text.
func (e gatherEnv) render(v any) (any, error) {
	switch x := v.(type) {
	case string:
		if m := gatherExpr.FindStringSubmatchIndex(x); m != nil && m[0] == 0 && m[1] == len(x) {
			val, err := e.eval(x[m[2]:m[3]])
			if t, ok := val.(time.Time); ok {
				val = t.Format(time.RFC3339)
			}
			return val, err
		}
		var firstErr error
		out := gatherExpr.ReplaceAllStringFunc(x, func(expr string) string {
			val, err := e.eval(expr[2 : len(expr)-1])
			if err != nil && firstErr == nil {
				firstErr = err
			}
			return gatherText(val)
		})
		return out, firstErr
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			val, err := e.render(item)
			if err != nil {
				return nil, err
			}
			out[i] = val
		}
		return out, nil
	case *jsObj:
		if x == nil {
			return x, nil
		}
		out := &jsObj{}
		for _, k := range x.keys {
			val, err := e.render(x.vals[k])
			if err != nil {
				return nil, err
			}
			out.set(k, val)
		}
		return out, nil
	}
	return v, nil
}

type gatherResult struct {
	ID, Tool   string
	Input      any
	OK         bool
	Error      string
	Text       string
	DurationMs int64
}

type gatherOutcome struct{ Results []gatherResult }

func (o gatherOutcome) failures() []string {
	var out []string
	for _, r := range o.Results {
		if !r.OK {
			out = append(out, "call "+r.ID+" failed: "+jsSlice(r.Error, 400))
		}
	}
	return out
}

// pagedCalls names the calls whose result the data source cut to a page,
// except the calls that take a page on purpose. A figure from a page is
// wrong when it must cover all rows.
func pagedCalls(plan gatherPlan, out gatherOutcome) []string {
	var paged []string
	for i, r := range out.Results {
		if !r.OK || i >= len(plan.Calls) || plan.Calls[i].PageOK {
			continue
		}
		parsed, err := jsParse([]byte(r.Text))
		if err != nil {
			continue
		}
		if notice := jsGet(parsed, "truncation"); jsTruthy(notice) {
			message, _ := jsGet(notice, "message").(string)
			paged = append(paged, "call "+r.ID+": "+jsSlice(orDefault(message, "the result is a page"), 300))
		}
	}
	return paged
}

const pagedAdvice = `When the output sums, counts or ranks these rows, change the query: let the data source aggregate, or return every row that a figure needs. When a call takes a short list on purpose, for example the latest row or a top ten, add "page_ok": true to that call.`

// gatherCaller runs one read call and gives the result text. A tool error
// is an error.
type gatherCaller func(ctx context.Context, tool string, input *jsObj) (string, error)

type gatherRun struct {
	Call  gatherCaller
	Emit  func(ctx context.Context, event any) error
	Now   time.Time
	Input any
}

func runGatherPlan(ctx context.Context, plan gatherPlan, run gatherRun) gatherOutcome {
	env := gatherEnv{now: run.Now, input: run.Input, results: map[string]any{}, failed: map[string]bool{}}
	ctx, cancel := context.WithTimeout(ctx, gatherTotalTimeout)
	defer cancel()
	emit := func(event any) {
		if run.Emit != nil {
			_ = run.Emit(context.WithoutCancel(ctx), event)
		}
	}
	var out gatherOutcome
	for _, c := range plan.Calls {
		started := time.Now()
		r := gatherResult{ID: c.ID, Tool: c.Tool, Input: c.Input}
		eventID := "gather-" + c.ID
		rendered, err := env.render(c.Input)
		input, _ := rendered.(*jsObj)
		if err == nil {
			r.Input = input
			emit(jsObjOf("type", "tool_start", "id", eventID, "name", c.Tool, "input", input, "label", toolStepLabel(c.Tool, input), "learned", true))
			callCtx, done := context.WithTimeout(ctx, gatherCallTimeout)
			if c.PageOK {
				callCtx = allowCutList(callCtx)
			}
			r.Text, err = run.Call(callCtx, c.Tool, input)
			done()
		} else {
			emit(jsObjOf("type", "tool_start", "id", eventID, "name", c.Tool, "input", c.Input, "label", toolStepLabel(c.Tool, c.Input), "learned", true))
		}
		r.DurationMs = time.Since(started).Milliseconds()
		end := jsObjOf("type", "tool_end", "id", eventID, "learned", true)
		if err != nil {
			r.Error = err.Error()
			env.failed[c.ID] = true
			end.set("error", r.Error)
			end.set("failed", true)
			end.set("label", toolFailLabel(c.Tool))
		} else {
			r.OK = true
			if parsed, perr := jsParse([]byte(r.Text)); perr == nil {
				env.results[c.ID] = parsed
			} else {
				env.results[c.ID] = r.Text
			}
			end.set("result", r.Text)
		}
		emit(end)
		out.Results = append(out.Results, r)
	}
	return out
}

// gatherCallerFor runs a plan's calls through the run's own tool server, so
// each call has the run's identity, policy, audit and trace. A DeepORG call
// that would write is refused.
func gatherCallerFor(b turnBinding, be toolBackend, tools *toolServer) gatherCaller {
	caller := graphjinCaller{OrgID: b.OrgID}
	if b.Kind != "agent-job" {
		caller.RunID = b.runID()
	}
	return func(ctx context.Context, tool string, input *jsObj) (string, error) {
		kind, name := gatherToolKind(tool), toolFamily(tool)
		switch kind {
		case "":
			return "", errors.New("a plan cannot call " + tool)
		case "web":
			if tools.webFetch == nil {
				return "", errors.New("this workflow has no allowed web hosts")
			}
			name = webfetch.BridgeTool
		case "graphjin":
			original := strings.TrimPrefix(name, gatherGraphjinPre)
			if q, ok := jsGet(input, "query").(string); ok && original == "execute_graphql" && graphqlOperationType(q) != "query" {
				return "", errors.New("the query is not a read query")
			}
			plan, err := be.planGraphjinMutation(ctx, graphjinToolCall{OrgID: caller.OrgID, RunID: caller.RunID, Name: original, Arguments: input})
			if err != nil {
				return "", err
			}
			if plan != nil {
				return "", errors.New("the call would write, and a plan holds read calls only")
			}
		}
		params, _ := json.Marshal(map[string]any{"name": name, "arguments": input})
		raw, rpcErr := tools.handle(ctx, "tools/call", params)
		if rpcErr != nil {
			return "", errors.New(rpcErr.Message)
		}
		msg, ok := raw.(json.RawMessage)
		if !ok {
			return "", errors.New("the tool gave no result")
		}
		result, err := jsParse(msg)
		if err != nil {
			return "", err
		}
		var texts []string
		for _, item := range jsArray(jsGet(result, "content")) {
			if s, ok := jsGet(item, "text").(string); ok {
				texts = append(texts, s)
			}
		}
		text := strings.Join(texts, "\n")
		if isToolResultError(result) {
			return "", errors.New(orDefault(jsSlice(text, 2000), "the call failed"))
		}
		if jsTrim(text) == "" {
			return "", errors.New("the call returned nothing")
		}
		return gatherCompact(text), nil
	}
}

// formatGathered is the block the agent turn receives. A result that is cut
// here is whole in a file of the run directory. The block names the file
// from orgRoot, the agent's working directory, because the agent's tools and
// the sandbox see that directory at different places.
// summary is what the computing script printed; with it, each result is
// shorter here.
func formatGathered(out gatherOutcome, orgRoot, runRoot, summary string) string {
	if len(out.Results) == 0 {
		return ""
	}
	dir := filepath.Join(runRoot, "gathered")
	_ = os.MkdirAll(dir, 0o755)
	left := gatherTotalChars
	blocks := make([]string, 0, len(out.Results))
	for _, r := range out.Results {
		status := "failed"
		if r.OK {
			status = "ok"
		}
		lines := []string{`<call id="` + r.ID + `" tool="` + r.Tool + `" status="` + status + `">`, "input: " + jsStringify(r.Input, false)}
		if !r.OK {
			lines = append(lines, "error: "+jsSlice(r.Error, 1000))
		} else {
			limit := max(0, min(gatherResultChars, left))
			if summary != "" {
				limit = min(limit, gatherResultWithCalc)
			}
			text := r.Text
			if utf16Len(text) > limit {
				file := filepath.Join(dir, r.ID+".json")
				text = jsSlice(text, limit) + "\n… " + groupThousands(utf16Len(r.Text)-limit) + " more characters"
				if os.WriteFile(file, []byte(r.Text), 0o644) == nil {
					shown := file
					if rel, err := filepath.Rel(orgRoot, file); err == nil && !strings.HasPrefix(rel, "..") {
						shown = rel
					}
					text += "; the full result is in the file " + filepath.ToSlash(shown) + " of the working directory"
				}
			}
			left -= min(limit, utf16Len(r.Text))
			lines = append(lines, "result:\n"+text)
		}
		blocks = append(blocks, strings.Join(append(lines, "</call>"), "\n"))
	}
	block := section("workflow_gathered_data", "body", strings.Join(blocks, "\n"))
	if summary != "" {
		block += "\n\n" + section("workflow_computed_summary", "body", summary)
	}
	return block
}
