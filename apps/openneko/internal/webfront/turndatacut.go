package webfront

import (
	"context"
	"strconv"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/parser"
)

type cutListAllowedKey struct{}

// allowCutList marks the calls of ctx as calls of a stored plan that takes
// a page on purpose.
func allowCutList(ctx context.Context) context.Context {
	return context.WithValue(ctx, cutListAllowedKey{}, "plan")
}

// allowPage marks the calls of ctx as calls that take a page on purpose.
// The page needs a limit of its own.
func allowPage(ctx context.Context) context.Context {
	if ctx.Value(cutListAllowedKey{}) != nil {
		return ctx
	}
	return context.WithValue(ctx, cutListAllowedKey{}, "page")
}

// allowScriptPages marks the calls of ctx as the calls of a script. A
// script that sets a limit reads its list page by page.
func allowScriptPages(ctx context.Context) context.Context {
	if ctx.Value(cutListAllowedKey{}) != nil {
		return ctx
	}
	return context.WithValue(ctx, cutListAllowedKey{}, "script")
}

// defaultListRows is the number of rows that DeepORG gives for a list with
// no limit in the query.
const defaultListRows = 20

// queryList is one field of a query that can hold a list of rows.
type queryList struct {
	// limit is the limit that the query sets, or -1 when the value of a
	// limit variable is not known.
	limit     int
	hasLimit  bool
	aggregate bool
}

var aggregatePrefixes = []string{"count_", "sum_", "avg_", "min_", "max_"}

// refuseCutList gives an error in place of a result when a list in it can
// be a part of the rows: a list with no limit that DeepORG cut at its
// default, or a list that holds as many rows as its own limit. The caller
// would take the part for the whole list. A call that takes a page on
// purpose passes when the list has a limit of its own, and so does a call
// of a script.
func refuseCutList(ctx context.Context, query string, variables any, result *jsObj) *jsObj {
	if result == nil || jsTruthy(jsGet(result, "isError")) {
		return result
	}
	allowed, _ := ctx.Value(cutListAllowedKey{}).(string)
	if allowed == "plan" {
		return result
	}
	page := allowed == "page" || allowed == "script"
	text := ""
	for _, item := range jsArray(jsGet(result, "content")) {
		if jsGet(item, "type") == "text" {
			part, _ := jsGet(item, "text").(string)
			text += part
		}
	}
	parsed, err := jsParse([]byte(text))
	if err != nil {
		return result
	}
	cut, full := partLists(query, variables, parsed)
	if page {
		// A page on purpose has a limit of its own.
		full = nil
	}
	if len(cut) == 0 && len(full) == 0 {
		return result
	}
	var message []string
	if allowed == "page" && len(cut) > 0 {
		message = append(message, "page_ok is for a list that has a limit of its own. Set limit and order_by on "+strings.Join(cut, ", ")+".")
	} else if len(cut) > 0 {
		message = append(message, "The query sets no limit on "+strings.Join(cut, ", ")+", so the data source gives only the first rows of it.")
	}
	if len(full) > 0 {
		message = append(message, "The list "+strings.Join(full, ", ")+" holds as many rows as its limit, so more rows can exist.")
	}
	message = append(message, "No rows are returned, because a count, a total or a ranking from a part of the rows is wrong.",
		"For a figure, let the data source aggregate: count_<column>, sum_<column>, or a group with order_by on the aggregate.",
		"For all rows, set a limit above the number of rows, with order_by.",
		"When you want only these rows on purpose, for example a top ten or one page that you show as a page, repeat the call with the tool argument page_ok set to true, next to query. Keep page_ok out of the GraphQL text.")
	return jsObjOf("content", []any{jsObjOf("type", "text", "text", strings.Join(message, " "))}, "isError", true)
}

// partLists names the lists of a result that can be a part of the rows.
// cut holds each list with no limit in the query that DeepORG cut at its
// default. full holds each list that holds as many rows as its own limit.
func partLists(query string, variables, parsed any) (cut, full []string) {
	noticed := map[string]bool{}
	for _, root := range jsArray(jsGet(jsGet(parsed, "truncation"), "roots")) {
		if path, _ := jsGet(root, "path").(string); path != "" {
			noticed[path] = true
		}
	}
	lists, order := queryLists(query, variables)
	for _, path := range order {
		l := lists[path]
		rows, found := mostRows(jsGet(parsed, "data"), strings.Split(path, "."))
		switch {
		case l.hasLimit && l.limit >= 0:
			if noticed[path] || (found && rows >= l.limit) {
				full = append(full, path+" (limit "+strconv.Itoa(l.limit)+")")
			}
		case l.hasLimit:
			if noticed[path] {
				full = append(full, path)
			}
		case noticed[path] || (found && rows >= defaultListRows && !l.aggregate):
			cut = append(cut, path)
		}
		delete(noticed, path)
	}
	for path := range noticed {
		cut = append(cut, path)
	}
	return cut, full
}

// queryLists gives each field of a query that selects fields of its own,
// by its dotted result path, in the order of the query. A query that does
// not parse gives none.
func queryLists(query string, variables any) (map[string]queryList, []string) {
	out := map[string]queryList{}
	var order []string
	doc, err := parser.ParseQuery(&ast.Source{Input: query})
	if err != nil {
		return out, nil
	}
	var walk func(set ast.SelectionSet, prefix string, depth int)
	walk = func(set ast.SelectionSet, prefix string, depth int) {
		if depth > 12 {
			return
		}
		for _, sel := range set {
			switch s := sel.(type) {
			case *ast.Field:
				if len(s.SelectionSet) == 0 {
					continue
				}
				path := prefix + s.Alias
				l := queryList{}
				for _, arg := range s.Arguments {
					if arg.Name != "limit" && arg.Name != "first" && arg.Name != "last" {
						continue
					}
					l.hasLimit, l.limit = true, -1
					raw := any(arg.Value.Raw)
					if arg.Value.Kind == ast.Variable {
						raw = jsGet(variables, arg.Value.Raw)
					}
					switch v := raw.(type) {
					case string:
						if n, err := strconv.Atoi(v); err == nil {
							l.limit = n
						}
					case float64:
						l.limit = int(v)
					}
				}
				for _, child := range s.SelectionSet {
					if f, ok := child.(*ast.Field); ok {
						for _, prefix := range aggregatePrefixes {
							l.aggregate = l.aggregate || strings.HasPrefix(f.Name, prefix)
						}
					}
				}
				if _, seen := out[path]; !seen {
					order = append(order, path)
				}
				out[path] = l
				walk(s.SelectionSet, path+".", depth+1)
			case *ast.InlineFragment:
				walk(s.SelectionSet, prefix, depth+1)
			case *ast.FragmentSpread:
				if def := doc.Fragments.ForName(s.Name); def != nil {
					walk(def.SelectionSet, prefix, depth+1)
				}
			}
		}
	}
	for _, op := range doc.Operations {
		if op.Operation == ast.Query {
			walk(op.SelectionSet, "", 0)
		}
	}
	return out, order
}

// mostRows gives the length of the longest list at path in data. A path
// that crosses a list of parent rows is followed in each parent.
func mostRows(data any, path []string) (int, bool) {
	current := []any{data}
	for _, key := range path {
		var next []any
		for _, node := range current {
			switch t := node.(type) {
			case *jsObj:
				if child, ok := t.vals[key]; ok {
					next = append(next, child)
				}
			case []any:
				for _, item := range t {
					if o, ok := item.(*jsObj); ok {
						if child, ok := o.vals[key]; ok {
							next = append(next, child)
						}
					}
				}
			}
		}
		if len(next) == 0 {
			return 0, false
		}
		current = next
	}
	most, found := 0, false
	for _, node := range current {
		if list, ok := node.([]any); ok {
			found = true
			most = max(most, len(list))
		}
	}
	return most, found
}
