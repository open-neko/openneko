package packs

import (
	"errors"
	"fmt"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/parser"
)

// CheckReceiptQuery accepts one read query whose root fields are plain
// selections of tables that the pack's database sources allow.
func CheckReceiptQuery(query string, tables map[string]bool) error {
	doc, err := parser.ParseQuery(&ast.Source{Input: query})
	if err != nil {
		return errors.New("the query is not valid GraphQL")
	}
	if len(doc.Operations) != 1 || doc.Operations[0].Operation != ast.Query || len(doc.Fragments) > 0 {
		return errors.New("the query must be one read query with no fragments")
	}
	op := doc.Operations[0]
	if len(op.VariableDefinitions) > 0 || len(op.Directives) > 0 {
		return errors.New("the query must have no variables and no directives")
	}
	for _, sel := range op.SelectionSet {
		if field, ok := sel.(*ast.Field); ok && !tables[field.Name] {
			return fmt.Errorf("the query reads %s, which no database source of the pack allows", field.Name)
		}
	}
	return plainSelections(op.SelectionSet)
}

func plainSelections(set ast.SelectionSet) error {
	for _, sel := range set {
		field, ok := sel.(*ast.Field)
		if !ok || len(field.Directives) > 0 {
			return errors.New("the query must select plain fields, with no fragments and no directives")
		}
		if err := plainSelections(field.SelectionSet); err != nil {
			return err
		}
	}
	return nil
}
