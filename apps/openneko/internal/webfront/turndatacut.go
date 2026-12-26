package webfront

import (
	"context"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/parser"
)

type cutListAllowedKey struct{}

// allowCutList marks the calls of ctx as calls that take a page on purpose.
func allowCutList(ctx context.Context) context.Context {
	return context.WithValue(ctx, cutListAllowedKey{}, true)
}

// refuseCutList gives an error in place of a result when DeepORG cut a list
// at its default row limit: the query set no limit on that list, so the
// caller would take the page for the whole list. A list with a limit of its
// own is a page on purpose and passes.
func refuseCutList(ctx context.Context, query string, result *jsObj) *jsObj {
	if result == nil || ctx.Value(cutListAllowedKey{}) != nil || jsTruthy(jsGet(result, "isError")) {
		return result
	}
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
	limited := listsWithLimit(query)
	var cut []string
	for _, root := range jsArray(jsGet(jsGet(parsed, "truncation"), "roots")) {
		if path, _ := jsGet(root, "path").(string); path != "" && !limited[path] {
			cut = append(cut, path)
		}
	}
	if len(cut) == 0 {
		return result
	}
	lists := "list " + cut[0]
	if len(cut) > 1 {
		lists = "lists " + strings.Join(cut, ", ")
	}
	message := "The query sets no limit on the " + lists + ", so the data source cut it at its default row limit. " +
		"No rows are returned, because a count, a total or a ranking from a part of the rows is wrong. " +
		"For a figure, let the data source aggregate: count_<column>, sum_<column>, or a group with order_by on the aggregate. " +
		"For the rows, set limit and order_by on the list, and read further pages with offset."
	return jsObjOf("content", []any{jsObjOf("type", "text", "text", message)}, "isError", true)
}

// listsWithLimit gives the dotted result path of each field of a query that
// sets limit, first or last. A query that does not parse gives none.
func listsWithLimit(query string) map[string]bool {
	out := map[string]bool{}
	doc, err := parser.ParseQuery(&ast.Source{Input: query})
	if err != nil {
		return out
	}
	var walk func(set ast.SelectionSet, prefix string, depth int)
	walk = func(set ast.SelectionSet, prefix string, depth int) {
		if depth > 12 {
			return
		}
		for _, sel := range set {
			switch s := sel.(type) {
			case *ast.Field:
				path := prefix + s.Alias
				for _, arg := range s.Arguments {
					if arg.Name == "limit" || arg.Name == "first" || arg.Name == "last" {
						out[path] = true
					}
				}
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
		walk(op.SelectionSet, "", 0)
	}
	return out
}
