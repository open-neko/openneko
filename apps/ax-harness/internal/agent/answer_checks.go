package agent

import (
	"encoding/json"
	"regexp"
	"strings"
	"sync"
	"unicode"

	ax "github.com/ax-llm/ax/packages/go"

	"github.com/open-neko/openneko/apps/ax-harness/figures"
)

// The checks of an answer are deterministic. They follow the checks of the
// agent of GraphJin (github.com/dosco/graphjin, agent/grounding.go and
// agent/figures.go, Apache License 2.0).

const (
	// typedFigureRefusals is the number of times one run sends a final step
	// back because it holds figures that the model typed.
	typedFigureRefusals = 2
	// computationRefusals is the number of times one run sends a final step
	// back because the database did not compute the figure that was asked.
	computationRefusals = 1
)

var (
	aggregateQueryPattern = regexp.MustCompile(`(?i)\b(?:count|sum|avg|min|max|stddev|variance)_[a-zA-Z0-9_]+`)
	orderByPattern        = regexp.MustCompile(`(?i)\border_by\s*:`)
	limitPattern          = regexp.MustCompile(`(?i)\b(?:limit|first|last)\s*:\s*(?:[1-9][0-9]*|\$[a-zA-Z_][a-zA-Z0-9_]*)`)
)

// maxEvidenceBytes bounds the text that the field check reads. Past it the
// check stops, so that missing evidence blocks nothing.
const maxEvidenceBytes = 4 << 20

// fieldPatterns match a name in the form of a field: snake_case and
// camelCase. A plain word matches neither.
var fieldPatterns = []*regexp.Regexp{
	regexp.MustCompile(`\b[A-Za-z][A-Za-z0-9]*(?:_[A-Za-z0-9]+)+\b`),
	regexp.MustCompile(`\b[a-z][a-z0-9]*(?:[A-Z][A-Za-z0-9]*)+\b`),
}

var codeFence = regexp.MustCompile("(?s)```.*?```")

// answerChecks holds what one run knows about its figures and its reads.
type answerChecks struct {
	ledger   figures.Ledger
	question string

	evidenceMu sync.Mutex
	evidence   strings.Builder
	overflow   bool

	mu sync.Mutex
	// active is true after a read of this turn gave a number. A turn that
	// read nothing has no data to check an answer against.
	active      bool
	rowRead     bool
	aggregate   bool
	ranked      bool
	typedSent   int
	computeSent int
	// sentBack reports each final step that a check sent back, by check.
	sentBack func(check string)
}

func isDataQueryTool(name string) bool {
	return strings.HasSuffix(name, "graphjin_execute_graphql") || strings.HasSuffix(name, "graphjin_execute_saved_query")
}

// observeTool records a finished tool call: its figures, and for a query of
// the data source whether the database computed or gave rows.
func (c *answerChecks) observeTool(name, effect, instruction string, raw json.RawMessage) {
	c.ledger.Add(figures.SourceData, string(raw))
	c.addEvidence(instruction, string(raw))
	if effect == "read" && len(figures.Scan(string(raw), false)) > 0 {
		c.mu.Lock()
		c.active = true
		c.mu.Unlock()
	}
	if !isDataQueryTool(name) {
		return
	}
	var input struct {
		Query string `json:"query"`
	}
	_ = json.Unmarshal([]byte(instruction), &input)
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case input.Query == "" || aggregateQueryPattern.MatchString(input.Query):
		c.aggregate = true
	case orderByPattern.MatchString(input.Query) && limitPattern.MatchString(input.Query):
		c.ranked, c.rowRead = true, true
	default:
		c.rowRead = true
	}
}

// observeCode records the figures that a code step computed.
func (c *answerChecks) observeCode(code string, result ax.Value) {
	c.ledger.AddCode(code, stepOutputs(result, true)...)
}

// refuseFinal gives the reason to send a final step back, or "".
func (c *answerChecks) refuseFinal(code string, result ax.Value) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.active && c.typedSent < typedFigureRefusals {
		if typed := c.ledger.Typed(code, stepOutputs(result, false)...); len(typed) > 0 {
			c.typedSent++
			c.noteSentBack("typed_figures")
			return "These figures are typed into your code, and no tool result of this turn and no message holds them: " + strings.Join(typed, ", ") +
				". A figure that you work out yourself can be wrong. Compute each one in code from the tool results, or let the data source compute it, and pass the computed value to final()."
		}
	}
	if c.computeSent < computationRefusals && c.rowRead && !c.aggregate {
		needs, needsOrder := computationIntent(c.question)
		if needs && !(c.ranked && rankedRowIntent(c.question)) {
			c.computeSent++
			c.noteSentBack("database_computation")
			requirement := "an aggregate field such as count_<column>, sum_<column>, avg_<column>, min_<column> or max_<column>"
			if needsOrder {
				requirement += ", with order_by on the aggregate"
			}
			return "The question asks for a count, a total, an average, an extreme or a ranking, and this turn read only rows. Let the data source compute the figure: run one query with " +
				requirement + ", and answer from that result. When the data source cannot compute it, compute it in code from all the rows, log the number of rows that you read, and say in the answer how you computed it."
		}
	}
	return ""
}

// stepOutputs gives what a code step printed, returned and handed on. With
// logs false it gives only what a final step hands on.
func stepOutputs(result ax.Value, logs bool) []string {
	step, ok := result.(map[string]ax.Value)
	if !ok {
		return nil
	}
	var out []string
	text := func(v ax.Value) {
		if v == nil {
			return
		}
		if s, ok := v.(string); ok {
			out = append(out, s)
		} else if data, err := json.Marshal(v); err == nil {
			out = append(out, string(data))
		}
	}
	if logs {
		if lines, ok := step["logs"].([]ax.Value); ok {
			for _, line := range lines {
				text(line)
			}
		} else {
			text(step["logs"])
		}
		if step["kind"] == "result" {
			text(step["result"])
		}
	}
	payload, ok := step["completion_payload"].(map[string]ax.Value)
	if !ok {
		payload = step
	}
	if payload["type"] == "final" || payload["type"] == "respond" {
		text(payload["args"])
	}
	return out
}

func foldWords(text string) string {
	return " " + strings.Join(strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}), " ") + " "
}

// computationIntent reports whether a question asks for a figure that the
// database must compute, and whether it asks for a ranking.
func computationIntent(question string) (aggregate, order bool) {
	padded := foldWords(question)
	if strings.TrimSpace(padded) == "" {
		return false, false
	}
	for _, phrase := range []string{"how many", "count", "count of", "total", "sum", "average", "avg", "mean", "minimum", "maximum", "highest", "lowest", "latest", "earliest"} {
		if strings.Contains(padded, " "+phrase+" ") {
			aggregate = true
			break
		}
	}
	for _, phrase := range []string{"top", "rank", "ranking"} {
		if strings.Contains(padded, " "+phrase+" ") {
			return true, true
		}
	}
	if strings.Contains(padded, " which ") || strings.Contains(padded, " who ") {
		for _, phrase := range []string{"most", "least", "highest", "lowest"} {
			if strings.Contains(padded, " "+phrase+" ") {
				return true, true
			}
		}
	}
	return aggregate, false
}

// rankedRowIntent reports whether rows in the order of the database, with a
// limit, answer the question: a top list, the latest row, an extreme.
func rankedRowIntent(question string) bool {
	padded := foldWords(question)
	for _, phrase := range []string{"how many", "count", "count of", "total", "sum", "average", "avg", "mean"} {
		if strings.Contains(padded, " "+phrase+" ") {
			return false
		}
	}
	for _, phrase := range []string{"top", "rank", "ranking", "minimum", "maximum", "highest", "lowest", "latest", "earliest"} {
		if strings.Contains(padded, " "+phrase+" ") {
			return true
		}
	}
	return (strings.Contains(padded, " which ") || strings.Contains(padded, " who ")) &&
		(strings.Contains(padded, " most ") || strings.Contains(padded, " least "))
}

// addEvidence records text in which the answer can find the fields it names.
func (c *answerChecks) addEvidence(texts ...string) {
	c.evidenceMu.Lock()
	defer c.evidenceMu.Unlock()
	for _, text := range texts {
		if c.overflow || c.evidence.Len()+len(text) > maxEvidenceBytes {
			c.overflow = true
			return
		}
		c.evidence.WriteString(strings.ToLower(text))
		c.evidence.WriteByte('\n')
	}
}

// unknownFields gives the field names in the sentences of an answer that no
// input and no tool result of the turn holds.
func (c *answerChecks) unknownFields(answer string) []string {
	c.evidenceMu.Lock()
	defer c.evidenceMu.Unlock()
	if c.overflow {
		return nil
	}
	evidence := c.evidence.String()
	prose := codeFence.ReplaceAllString(answer, " ")
	var out []string
	seen := map[string]bool{}
	for _, pattern := range fieldPatterns {
		for _, token := range pattern.FindAllString(prose, -1) {
			lower := strings.ToLower(token)
			if len(token) < 5 || seen[lower] || strings.Contains(evidence, lower) {
				continue
			}
			seen[lower] = true
			if out = append(out, token); len(out) == 8 {
				return out
			}
		}
	}
	return out
}

// report gives the figures of an answer with their sources, and the field
// names that the turn does not hold. It is empty for a turn that read nothing.
func (c *answerChecks) report(answer string) ([]figures.Figure, []string) {
	c.mu.Lock()
	active := c.active
	c.mu.Unlock()
	if !active {
		return nil, nil
	}
	return c.ledger.Attribute(answer), c.unknownFields(answer)
}

func (c *answerChecks) noteSentBack(check string) {
	if c.sentBack != nil {
		c.sentBack(check)
	}
}
