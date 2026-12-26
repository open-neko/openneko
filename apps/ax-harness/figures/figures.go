// Package figures names a source for each number in an answer.
//
// The method and the number rules come from the agent of GraphJin
// (github.com/dosco/graphjin, agent/figures.go, Apache License 2.0).
package figures

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// The sources of a figure, in the order in which a figure is credited.
const (
	// SourceData is a tool result of this turn.
	SourceData = "data"
	// SourceCode is a value that the code of the agent computed in this turn.
	// A number written as a literal in the code is copied, not computed.
	SourceCode = "code"
	// SourcePrompt is the turn's input: the words of the person, the earlier
	// conversation, the memories and the instructions.
	SourcePrompt = "prompt"
)

var sourceOrder = []string{SourceData, SourceCode, SourcePrompt}

// Figure is one number in an answer and its source. An empty Source means
// that no source of the turn holds the number.
type Figure struct {
	Text   string `json:"text"`
	Source string `json:"source,omitempty"`
}

// Unverified gives the figures that no source holds.
func Unverified(figures []Figure) []string {
	var out []string
	for _, f := range figures {
		if f.Source == "" {
			out = append(out, f.Text)
		}
	}
	return out
}

// Ledger holds the numbers that each source showed in one turn.
type Ledger struct {
	mu     sync.Mutex
	values map[string]map[float64]bool
}

func (l *Ledger) put(source string, value float64) {
	if l.values == nil {
		l.values = map[string]map[float64]bool{}
	}
	if l.values[source] == nil {
		l.values[source] = map[float64]bool{}
	}
	l.values[source][math.Abs(value)] = true
}

// Add records the numbers of texts for source.
func (l *Ledger) Add(source string, texts ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, text := range texts {
		divisors := statedUnitDivisors(text)
		for _, n := range Scan(text, false) {
			l.put(source, n.Value)
			if n.percent {
				l.put(source, n.Value/100)
			}
			for _, d := range divisors {
				l.put(source, n.Value/d)
			}
		}
	}
}

// AddCode records the numbers that a code step computed. outputs holds what
// the step printed, returned and handed on. A number that the code holds as
// a literal is left to its real source.
func (l *Ledger) AddCode(code string, outputs ...string) {
	literals := map[float64]bool{}
	for _, n := range Scan(code, false) {
		literals[math.Abs(n.Value)] = true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, text := range outputs {
		for _, n := range Scan(text, false) {
			if literals[math.Abs(n.Value)] {
				continue
			}
			l.put(SourceCode, n.Value)
			if n.percent {
				l.put(SourceCode, n.Value/100)
			}
		}
	}
}

// Attribute names a source for each checkable figure in answer.
func (l *Ledger) Attribute(answer string) []Figure {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []Figure
	seen := map[string]bool{}
	for _, n := range Scan(answer, true) {
		if seen[n.Text] {
			continue
		}
		seen[n.Text] = true
		out = append(out, Figure{Text: n.Text, Source: l.sourceOf(n)})
	}
	return out
}

// Typed gives the figures of outputs that the code holds as literals and
// that neither the data nor the prompt holds: the model worked them out
// itself and typed the result.
func (l *Ledger) Typed(code string, outputs ...string) []string {
	literals := map[float64]bool{}
	for _, n := range Scan(code, false) {
		literals[math.Abs(n.Value)] = true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	seen := map[string]bool{}
	for _, text := range outputs {
		for _, n := range Scan(text, true) {
			if !literals[math.Abs(n.Value)] || seen[n.Text] || l.sourceOf(n) != "" {
				continue
			}
			seen[n.Text] = true
			out = append(out, n.Text)
		}
	}
	return out
}

func (l *Ledger) sourceOf(n Number) string {
	for _, source := range sourceOrder {
		for v := range l.values[source] {
			if n.matches(v) {
				return source
			}
		}
	}
	return ""
}

// statedUnits are minor units that a source can name for its numbers. A
// source that says its numbers are cents also holds the value in the unit
// that people read.
var statedUnits = []struct {
	pattern *regexp.Regexp
	divisor float64
}{
	{regexp.MustCompile(`(?i)(?:\b|_)(?:cents|pence)\b`), 100},
	{regexp.MustCompile(`(?:\b|_)ms\b|(?i:\bmilliseconds\b)`), 1000},
}

func statedUnitDivisors(text string) []float64 {
	var out []float64
	for _, u := range statedUnits {
		if u.pattern.MatchString(text) {
			out = append(out, u.divisor)
		}
	}
	return out
}

// Number is one number found in a text.
type Number struct {
	Text  string
	Value float64
	// unit is the smallest step that the text shows: 0.01 for "4.25".
	unit    float64
	percent bool
}

// matches reports whether v, rounded to the precision of the figure, is the
// figure. Rounding is the only tolerance.
func (n Number) matches(v float64) bool {
	got, want := math.Abs(v), math.Abs(n.Value)
	if math.Abs(got-want) <= n.unit/2+1e-9*math.Max(1, want) {
		return true
	}
	return n.percent && math.Abs(got*100-want) <= n.unit/2+1e-9*math.Max(1, want)
}

var (
	numberPattern = regexp.MustCompile(`[-+−]?\$?\d[\d,]*(?:\.\d+)?(?:\s?(?:bn|[kKmMbB])\b)?%?`)
	datePatterns  = []*regexp.Regexp{
		regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}(?:[T ]\d{2}:\d{2}(?::\d{2}(?:\.\d+)?)?(?:Z|[+-]\d{2}:?\d{2})?)?\b`),
		regexp.MustCompile(`\b\d{1,2}:\d{2}(?::\d{2})?\b`),
		regexp.MustCompile(`(?i)\b(?:jan|feb|mar|apr|may|jun|jul|aug|sep|sept|oct|nov|dec)[a-z]*\.?\s+\d{1,2}(?:st|nd|rd|th)?(?:,?\s+\d{4})?\b`),
		regexp.MustCompile(`(?i)\b\d{1,2}(?:st|nd|rd|th)?\s+(?:jan|feb|mar|apr|may|jun|jul|aug|sep|sept|oct|nov|dec)[a-z]*\.?(?:,?\s+\d{4})?\b`),
		regexp.MustCompile(`(?m)^\s*\d+[.)]\s`),
	}
)

// Scan finds the numbers in text. For an answer (checkable) it leaves out
// what is not a reported figure: dates, times, list markers, identifiers
// such as INV-1042 or Q3, years, and bare counts up to ten.
func Scan(text string, checkable bool) []Number {
	if text == "" {
		return nil
	}
	for _, p := range datePatterns {
		text = p.ReplaceAllStringFunc(text, func(s string) string { return strings.Repeat(" ", len(s)) })
	}
	var out []Number
	for _, loc := range numberPattern.FindAllStringIndex(text, -1) {
		start, end := loc[0], loc[1]
		for end > start+1 && text[end-1] == ',' {
			end--
		}
		if checkable && partOfIdentifier(text, start, end) {
			continue
		}
		n, ok := parse(text[start:end])
		if !ok {
			continue
		}
		if checkable && n.bareInteger() && (math.Abs(n.Value) <= 10 || isYear(n)) {
			continue
		}
		out = append(out, n)
	}
	return out
}

func (n Number) bareInteger() bool {
	return !n.percent && n.unit == 1 && !strings.ContainsAny(n.Text, "$,")
}

func isYear(n Number) bool {
	return n.Value >= 1900 && n.Value <= 2100 && len(strings.TrimLeft(n.Text, "+-−")) == 4
}

// partOfIdentifier reports digits joined to letters or to code punctuation:
// Q3, v2.1, INV-1042, 1/2, item_7.
func partOfIdentifier(text string, start, end int) bool {
	if start > 0 {
		prev := text[start-1]
		if isWordByte(prev) || prev == '.' || prev == '/' || prev == '#' {
			return true
		}
		if prev == '-' && start > 1 && isWordByte(text[start-2]) {
			return true
		}
	}
	if end < len(text) {
		next := text[end]
		if isWordByte(next) {
			return true
		}
		if (next == '-' || next == '.' || next == ':' || next == '/') && end+1 < len(text) && isDigit(text[end+1]) {
			return true
		}
	}
	return false
}

func isWordByte(b byte) bool {
	return b == '_' || isDigit(b) || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

func parse(raw string) (Number, bool) {
	n := Number{Text: strings.TrimSpace(raw), unit: 1}
	s := strings.TrimLeft(strings.TrimSpace(raw), "+-−")
	if strings.HasSuffix(s, "%") {
		n.percent = true
		s = strings.TrimSuffix(s, "%")
	}
	s = strings.TrimPrefix(s, "$")
	scale := 1.0
	lower := strings.ToLower(s)
	switch {
	case strings.HasSuffix(lower, "bn"):
		scale, s = 1e9, strings.TrimSpace(s[:len(s)-2])
	case strings.HasSuffix(lower, "k"):
		scale, s = 1e3, strings.TrimSpace(s[:len(s)-1])
	case strings.HasSuffix(lower, "m"):
		scale, s = 1e6, strings.TrimSpace(s[:len(s)-1])
	case strings.HasSuffix(lower, "b"):
		scale, s = 1e9, strings.TrimSpace(s[:len(s)-1])
	}
	s = strings.ReplaceAll(s, ",", "")
	if s == "" {
		return n, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return n, false
	}
	decimals := 0
	if i := strings.IndexByte(s, '.'); i >= 0 {
		decimals = len(s) - i - 1
	}
	n.Value = v * scale
	n.unit = math.Pow(10, -float64(decimals)) * scale
	return n, true
}
