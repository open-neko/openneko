package webfront

import (
	"errors"
	"slices"
	"strings"

	"github.com/open-neko/neko/apps/openneko/internal/packs"
)

// packSourceLimits is what a database source of a pack allows: its tables,
// and the columns that stay blocked. A column entry "table.column" blocks the
// column on that table; a bare "column" blocks it on every table.
type packSourceLimits struct {
	source         string
	tablePrefix    string
	tables         []string
	blockedColumns []string
}

func packDatabaseSourceLimits(bundle *packs.Bundle) (*packSourceLimits, error) {
	for _, art := range bundle.Artifacts {
		v := art.Record()
		if art.Kind != packs.KindSource || v["kind"] != "database" {
			continue
		}
		allow, _ := v["allowlist"].(map[string]any)
		tables, _ := allow["tables"].([]any)
		if len(tables) == 0 {
			continue
		}
		out := &packSourceLimits{source: packString(v["name"]), tablePrefix: packStringOr(v["table_prefix"])}
		for _, t := range tables {
			out.tables = append(out.tables, packString(t))
		}
		block, _ := v["blocklist"].(map[string]any)
		columns, _ := block["columns"].([]any)
		for _, c := range columns {
			out.blockedColumns = append(out.blockedColumns, packString(c))
		}
		return out, nil
	}
	return nil, errors.New("the pack declares no database source with allowed tables")
}

func (l *packSourceLimits) prefix(inputs map[string]any) (string, error) {
	if l.tablePrefix == "" {
		return "", nil
	}
	return renderPackTemplate(l.tablePrefix, inputs)
}

// split keeps the declared tables that the database holds, and blocks every
// other table of the database.
func (l *packSourceLimits) split(prefix string, databaseTables []string) (available, blocked []string) {
	available, blocked = []string{}, []string{}
	declared := map[string]bool{}
	for _, name := range l.tables {
		declared[prefix+name] = true
		if slices.Contains(databaseTables, prefix+name) {
			available = append(available, name)
		}
	}
	for _, name := range databaseTables {
		if !declared[name] {
			blocked = append(blocked, name)
		}
	}
	return available, blocked
}

func (l *packSourceLimits) columnsBlockedOn(table string) []string {
	var out []string
	for _, entry := range l.blockedColumns {
		owner, column, qualified := strings.Cut(entry, ".")
		if !qualified {
			column = owner
		} else if owner != table {
			continue
		}
		if !slices.Contains(out, column) {
			out = append(out, column)
		}
	}
	return out
}

func (l *packSourceLimits) graphjinTables(prefix string, available []string) []any {
	out := []any{}
	for _, name := range l.tables {
		if !slices.Contains(available, name) {
			continue
		}
		table := map[string]any{"name": name, "table": prefix + name, "source": l.source, "database": l.source, "read_only": true}
		if blocked := l.columnsBlockedOn(name); blocked != nil {
			table["blocklist"] = blocked
		}
		out = append(out, table)
	}
	return out
}

func packSourceRelationships(bundle *packs.Bundle, source string, available []string) []any {
	out := []any{}
	for _, art := range bundle.Artifacts {
		if art.Kind != packs.KindRelationships {
			continue
		}
		v := art.Record()
		if packString(v["source"]) != source {
			continue
		}
		list, _ := v["relationships"].([]any)
		for _, item := range list {
			rel := jsObjMap(item)
			left, right := packString(rel["left"]), packString(rel["right"])
			if slices.Contains(available, strings.Split(left, ".")[0]) && slices.Contains(available, strings.Split(right, ".")[0]) {
				out = append(out, map[string]any{"from": source + ":" + left, "to": source + ":" + right})
			}
		}
	}
	return out
}
