package packs

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// ProbeLimits are the tables that a probe statement may read and the
// columns that it may not name.
type ProbeLimits struct {
	Tables         []string
	BlockedTables  []string
	BlockedColumns []string
}

// ProbeLimitsOf reads the allowlist and blocklist of a database source.
// allowlist.probe_tables are tables that only a probe reads.
func ProbeLimitsOf(source map[string]any) ProbeLimits {
	list := func(block, key string) []string {
		b, _ := source[block].(map[string]any)
		items, _ := b[key].([]any)
		var out []string
		for _, item := range items {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return ProbeLimits{
		Tables:         append(list("allowlist", "tables"), list("allowlist", "probe_tables")...),
		BlockedTables:  list("blocklist", "tables"),
		BlockedColumns: list("blocklist", "columns"),
	}
}

func (l ProbeLimits) columnBlocked(table, column string) bool {
	for _, entry := range l.BlockedColumns {
		owner, name, qualified := strings.Cut(entry, ".")
		if !qualified {
			name, owner = owner, table
		}
		if owner == table && strings.EqualFold(name, column) {
			return true
		}
	}
	return false
}

var (
	probeFunctions = []string{"COALESCE", "IFNULL", "NULLIF", "LOWER", "UPPER", "TRIM", "COUNT", "MIN", "MAX", "SUM"}
	probeGroupings = []string{"IN", "AND", "OR", "NOT", "WHERE", "ON"}
	probeRefused   = []string{"SELECT", "FROM", "INTO", "UNION", "JOIN", "FOR", "LOCK", "SHARE", "OUTFILE", "DUMPFILE",
		"PROCEDURE", "HANDLER", "WINDOW", "OVER", "INFORMATION_SCHEMA", "MYSQL", "PERFORMANCE_SCHEMA", "SYS"}
	probeTail = []string{"WHERE", "ORDER", "GROUP", "LIMIT"}
)

type probeToken struct {
	text  string
	kind  byte
	table string
}

func probeTokens(statement string) ([]probeToken, error) {
	var out []probeToken
	runes := []rune(statement)
	for i := 0; i < len(runes); {
		c := runes[i]
		switch {
		case unicode.IsSpace(c):
			i++
		case c == '\'':
			j := i + 1
			for ; j < len(runes); j++ {
				if runes[j] == '\\' {
					return nil, errors.New("a probe statement may not use a backslash in a string")
				}
				if runes[j] == '\'' {
					if j+1 < len(runes) && runes[j+1] == '\'' {
						j++
						continue
					}
					break
				}
			}
			if j >= len(runes) {
				return nil, errors.New("a probe statement has a string with no end")
			}
			out = append(out, probeToken{text: string(runes[i : j+1]), kind: 's'})
			i = j + 1
		case c == '{':
			j := i
			for j < len(runes) && runes[j] != '}' {
				j++
			}
			if j >= len(runes) {
				return nil, errors.New("a probe statement has a table name with no end")
			}
			name, ok := strings.CutPrefix(string(runes[i+1:j]), "table:")
			if !ok || !sqlIdentifier.MatchString(name) {
				return nil, errors.New("a probe statement names a table as {table:name}")
			}
			out = append(out, probeToken{text: string(runes[i : j+1]), kind: 't', table: name})
			i = j + 1
		case c == '`':
			j := i + 1
			for j < len(runes) && runes[j] != '`' {
				j++
			}
			if j >= len(runes) || !sqlIdentifier.MatchString(string(runes[i+1:j])) {
				return nil, errors.New("a probe statement has an invalid quoted name")
			}
			out = append(out, probeToken{text: string(runes[i+1 : j]), kind: 'w'})
			i = j + 1
		case c == '_' || unicode.IsLetter(c) || unicode.IsDigit(c):
			j := i
			for j < len(runes) && (runes[j] == '_' || unicode.IsLetter(runes[j]) || unicode.IsDigit(runes[j])) {
				j++
			}
			out = append(out, probeToken{text: string(runes[i:j]), kind: 'w'})
			i = j
		case strings.ContainsRune("(),.?*=<>!+-/%", c):
			if c == '-' && i+1 < len(runes) && runes[i+1] == '-' || c == '/' && i+1 < len(runes) && runes[i+1] == '*' {
				return nil, errors.New("a probe statement may not hold a comment")
			}
			out = append(out, probeToken{text: string(c), kind: 'p'})
			i++
		default:
			return nil, fmt.Errorf("a probe statement may not use %q", c)
		}
	}
	return out, nil
}

// CheckProbeStatement accepts one SELECT from one declared table, with no
// join, no subquery, no comment and only a few plain functions. It refuses
// a table that the source does not allow and a column that it blocks.
func CheckProbeStatement(statement string, limits ProbeLimits) error {
	tokens, err := probeTokens(statement)
	if err != nil {
		return err
	}
	if len(tokens) < 4 || !strings.EqualFold(tokens[0].text, "SELECT") {
		return errors.New("a probe statement must be one plain SELECT")
	}
	from := -1
	for i, t := range tokens[1:] {
		if t.kind == 'w' && strings.EqualFold(t.text, "FROM") {
			if from >= 0 {
				return errors.New("a probe statement reads one table only")
			}
			from = i + 1
		}
	}
	if from < 0 || from+1 >= len(tokens) || tokens[from+1].kind != 't' {
		return errors.New("a probe statement reads one table as FROM {table:name}")
	}
	table := tokens[from+1].table
	if !slices.Contains(limits.Tables, table) || slices.Contains(limits.BlockedTables, table) {
		return fmt.Errorf("a probe statement reads %s, which the source does not allow", table)
	}
	if next := from + 2; next < len(tokens) && !(tokens[next].kind == 'w' && slices.ContainsFunc(probeTail, func(w string) bool { return strings.EqualFold(w, tokens[next].text) })) {
		return errors.New("a probe statement reads one table only")
	}
	for i, t := range tokens {
		upper := strings.ToUpper(t.text)
		switch t.kind {
		case 't':
			if i != from+1 {
				return errors.New("a probe statement reads one table only")
			}
		case 'p':
			if t.text == "*" && (i == 0 || tokens[i-1].text != "(" || i < 2 || !strings.EqualFold(tokens[i-2].text, "COUNT")) {
				return errors.New("a probe statement names each column it reads")
			}
		case 'w':
			if i != 0 && i != from && slices.Contains(probeRefused, upper) {
				return fmt.Errorf("a probe statement may not use %s", t.text)
			}
			if i+1 < len(tokens) && tokens[i+1].text == "(" && !slices.Contains(probeFunctions, upper) && !slices.Contains(probeGroupings, upper) {
				return fmt.Errorf("a probe statement may not call %s", t.text)
			}
			if limits.columnBlocked(table, t.text) {
				return fmt.Errorf("a probe statement may not read the blocked column %s", t.text)
			}
		}
	}
	return nil
}

// BlockedProbeColumn reports whether a probe that reads table may use the
// column name, for a discover key or value.
func (l ProbeLimits) BlockedProbeColumn(table, column string) bool {
	return l.columnBlocked(table, column)
}

// ProbeStatementTable is the table that a checked probe statement reads.
func ProbeStatementTable(statement string) string {
	m := sqlTable.FindStringSubmatch(statement)
	if m == nil {
		return ""
	}
	return m[1]
}
