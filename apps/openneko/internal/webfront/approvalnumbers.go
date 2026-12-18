package webfront

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

var (
	agentNumber  = regexp.MustCompile(`([$€£]\s?)?\d[\d,]*(\.\d+)?`)
	shoutedWord  = regexp.MustCompile(`\b[A-Z]{4,}\b`)
	numberUnits  = []string{"day", "days", "week", "weeks", "month", "months", "year", "years", "hour", "hours", "minute", "minutes", "%", "percent"}
	monthPrefixs = []string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}
)

// calmCaps writes words in capitals in normal case: "CARGO TRANSPORT 5"
// gives "Cargo Transport 5". Codes with digits or short words stay.
func calmCaps(s string) string {
	return shoutedWord.ReplaceAllStringFunc(s, func(w string) string {
		return w[:1] + strings.ToLower(w[1:])
	})
}

// unmatchedAgentNumber gives the first money amount or quantity in the
// agent's texts that the order does not hold. The order holds a number as a
// field value, as quantity times unit price of a line, or as the sum of
// those over the lines. Numbers in names, dates and durations are not
// checked.
func unmatchedAgentNumber(body any, texts []string) (string, bool) {
	known := orderNumbers(body)
	for _, text := range texts {
		for _, at := range agentNumber.FindAllStringSubmatchIndex(text, -1) {
			start, end := at[0], at[1]
			token := text[start:end]
			money := at[2] >= 0
			if !money && skipNumber(text, start, end) {
				continue
			}
			value, err := strconv.ParseFloat(strings.NewReplacer(",", "", "$", "", "€", "", "£", "", " ", "").Replace(token), 64)
			if err != nil {
				continue
			}
			if !holdsNumber(known, value) {
				return strings.TrimSpace(token), true
			}
		}
	}
	return "", false
}

func skipNumber(text string, start, end int) bool {
	before, after := []rune(text[:start]), []rune(text[end:])
	if n := len(before); n > 0 && (unicode.IsLetter(before[n-1]) || strings.ContainsRune("-/#:", before[n-1])) {
		return before[n-1] != '#'
	}
	if len(after) > 0 && (unicode.IsLetter(after[0]) || strings.ContainsRune("-/", after[0])) {
		return true
	}
	next := strings.ToLower(strings.TrimSpace(string(after)))
	for _, unit := range numberUnits {
		if strings.HasPrefix(next, unit) && (len(next) == len(unit) || !unicode.IsLetter([]rune(next)[len([]rune(unit))])) {
			return true
		}
	}
	words := strings.Fields(strings.ToLower(string(before)))
	for i := len(words) - 1; i >= 0 && i >= len(words)-2; i-- {
		for _, month := range monthPrefixs {
			if strings.HasPrefix(strings.Trim(words[i], ",."), month) {
				return true
			}
		}
	}
	return false
}

func holdsNumber(known []float64, v float64) bool {
	for _, k := range known {
		if math.Abs(k-v) < 0.005 {
			return true
		}
	}
	return false
}

// orderNumbers is every number of the order with the line products and
// their sums.
func orderNumbers(body any) []float64 {
	var out []float64
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case *jsObj:
			quantity, qok := orderNumber(x.vals["quantity"])
			price, pok := orderNumber(x.vals["unit_price"])
			if qok && pok {
				out = append(out, quantity*price)
			}
			for _, k := range x.ordered() {
				walk(x.vals[k])
			}
		case []any:
			var quantities, totals float64
			for _, item := range x {
				o, _ := item.(*jsObj)
				q, qok := orderNumber(jsGet(o, "quantity"))
				p, pok := orderNumber(jsGet(o, "unit_price"))
				if qok {
					quantities += q
				}
				if qok && pok {
					totals += q * p
				}
				walk(item)
			}
			out = append(out, quantities, math.Round(totals*100)/100)
		default:
			if n, ok := orderNumber(x); ok {
				out = append(out, n)
			}
		}
	}
	walk(body)
	return out
}

func orderNumber(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case string:
		n, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return n, err == nil
	}
	return 0, false
}
