package packs

import (
	"fmt"
	"math"
	"math/big"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// OrderedObject is a JSON object that keeps JavaScript key order. The price
// check pairs before and after values by position, so plain maps sort keys.
type OrderedObject interface {
	ObjectKeys() []string
	ObjectValue(key string) any
}

func orderedEntries(v any) ([]string, func(string) any, bool) {
	switch t := v.(type) {
	case OrderedObject:
		if t == nil || reflect.ValueOf(t).IsNil() {
			return nil, nil, false
		}
		return t.ObjectKeys(), t.ObjectValue, true
	case map[string]any:
		if t == nil {
			return nil, nil, false
		}
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		slices.SortFunc(keys, utf16Less)
		return keys, func(k string) any { return t[k] }, true
	}
	return nil, nil, false
}

var jsDecimalRe = regexp.MustCompile(`^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?$`)

func jsStringNumber(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, true
	}
	if len(s) > 2 && s[0] == '0' {
		base := map[byte]int{'x': 16, 'X': 16, 'o': 8, 'O': 8, 'b': 2, 'B': 2}[s[1]]
		if base != 0 {
			n, ok := new(big.Int).SetString(s[2:], base)
			if !ok {
				return 0, false
			}
			f, _ := new(big.Float).SetInt(n).Float64()
			return f, !math.IsInf(f, 0)
		}
	}
	if !jsDecimalRe.MatchString(s) {
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	return f, err == nil && !math.IsInf(f, 0)
}

func jsArrayString(list []any) (string, bool) {
	parts := make([]string, len(list))
	for i, item := range list {
		switch t := item.(type) {
		case nil:
		case string:
			parts[i] = t
		case float64:
			parts[i] = numberText(t)
		case bool:
			parts[i] = strconv.FormatBool(t)
		case []any:
			s, ok := jsArrayString(t)
			if !ok {
				return "", false
			}
			parts[i] = s
		default:
			return "", false
		}
	}
	return strings.Join(parts, ","), true
}

func finiteNumber(value any) (float64, bool) {
	switch t := value.(type) {
	case nil:
		return 0, false
	case float64:
		return t, !math.IsNaN(t) && !math.IsInf(t, 0)
	case int:
		return float64(t), true
	case bool:
		if t {
			return 1, true
		}
		return 0, true
	case string:
		if t == "" {
			return 0, false
		}
		return jsStringNumber(t)
	case []any:
		s, ok := jsArrayString(t)
		if !ok {
			return 0, false
		}
		return jsStringNumber(s)
	}
	return 0, false
}

func numbersForKeys(value any, keys ...string) []float64 {
	values := []float64{}
	var visit func(item any)
	visit = func(item any) {
		if list, ok := item.([]any); ok {
			for _, child := range list {
				visit(child)
			}
			return
		}
		names, get, ok := orderedEntries(item)
		if !ok {
			return
		}
		for _, k := range names {
			child := get(k)
			if slices.Contains(keys, strings.ToLower(k)) {
				if n, ok := finiteNumber(child); ok {
					values = append(values, n)
				}
			}
			visit(child)
		}
	}
	visit(value)
	return values
}

// pairedNumbers pairs each number of the keys in after with the number at
// the same place in before. A list item that names its attribute in
// pairName pairs with the before item of the same name; other items pair by
// position.
func pairedNumbers(before, after any, pairName string, keys []string) [][2]float64 {
	var out [][2]float64
	var visit func(b, a any)
	visit = func(b, a any) {
		if list, ok := a.([]any); ok {
			prior, _ := b.([]any)
			for i, item := range list {
				var match any
				if code, named := pairCode(item, pairName); named {
					for _, p := range prior {
						if other, ok := pairCode(p, pairName); ok && other == code {
							match = p
							break
						}
					}
				} else if i < len(prior) {
					match = prior[i]
				}
				visit(match, item)
			}
			return
		}
		names, get, ok := orderedEntries(a)
		if !ok {
			return
		}
		_, getBefore, hasBefore := orderedEntries(b)
		for _, k := range names {
			var was any
			if hasBefore {
				was = getBefore(k)
			}
			if slices.Contains(keys, strings.ToLower(k)) {
				n, okNext := finiteNumber(get(k))
				p, okPrior := finiteNumber(was)
				if okNext && okPrior {
					out = append(out, [2]float64{p, n})
				}
			}
			visit(was, get(k))
		}
	}
	visit(before, after)
	return out
}

func pairCode(item any, pairName string) (string, bool) {
	if pairName == "" {
		return "", false
	}
	names, get, ok := orderedEntries(item)
	if !ok || !slices.Contains(names, pairName) {
		return "", false
	}
	code, ok := get(pairName).(string)
	return code, ok
}

func stringForKeys(value any, keys ...string) string {
	if list, ok := value.([]any); ok {
		for _, child := range list {
			if found := stringForKeys(child, keys...); found != "" {
				return found
			}
		}
		return ""
	}
	names, get, ok := orderedEntries(value)
	if !ok {
		return ""
	}
	for _, k := range names {
		child := get(k)
		if s, isString := child.(string); isString && slices.Contains(keys, strings.ToLower(k)) && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
		if found := stringForKeys(child, keys...); found != "" {
			return found
		}
	}
	return ""
}

func jsToFixed2(f float64) string {
	r := new(big.Rat).SetFloat64(f)
	r.Mul(r, big.NewRat(100, 1))
	r.Add(r, big.NewRat(1, 2))
	n := new(big.Int).Div(r.Num(), r.Denom())
	s := n.String()
	for len(s) < 3 {
		s = "0" + s
	}
	return s[:len(s)-2] + "." + s[len(s)-2:]
}

var dateOnlyRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

func parseJSDate(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if dateOnlyRe.MatchString(s) {
		t, err := time.Parse("2006-01-02", s)
		return t, err == nil
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05.999999999", "2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02 15:04"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func asStringMap(v any) (map[string]any, bool) {
	if m, ok := v.(map[string]any); ok {
		return m, true
	}
	return nil, false
}

type orderedSpread struct {
	keys []string
	vals map[string]any
}

func (o *orderedSpread) ObjectKeys() []string       { return o.keys }
func (o *orderedSpread) ObjectValue(key string) any { return o.vals[key] }

func (o *orderedSpread) add(v any) {
	if list, ok := v.([]any); ok {
		for i, item := range list {
			o.set(strconv.Itoa(i), item)
		}
		return
	}
	if keys, get, ok := orderedEntries(v); ok {
		for _, k := range keys {
			o.set(k, get(k))
		}
	}
}

func (o *orderedSpread) set(k string, v any) {
	if _, ok := o.vals[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.vals[k] = v
}

func plural(count int, singular string, pluralForm ...string) string {
	p := singular + "s"
	if len(pluralForm) > 0 && pluralForm[0] != "" {
		p = pluralForm[0]
	}
	if count == 1 {
		return fmt.Sprintf("%d %s", count, singular)
	}
	return fmt.Sprintf("%d %s", count, p)
}

func hasKey(value any, expected string) bool {
	if list, ok := value.([]any); ok {
		for _, item := range list {
			if hasKey(item, expected) {
				return true
			}
		}
		return false
	}
	rec, ok := asStringMap(value)
	if !ok {
		return false
	}
	for k, child := range rec {
		if strings.ToLower(k) == expected || hasKey(child, expected) {
			return true
		}
	}
	return false
}

func strPtr(s string) *string { return &s }
