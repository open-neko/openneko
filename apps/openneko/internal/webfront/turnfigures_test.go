package webfront

import (
	"reflect"
	"testing"
)

func TestUnverifiedFigures(t *testing.T) {
	reported := []any{
		jsObjOf("text", "378", "source", "data"),
		jsObjOf("text", "4,012"),
		jsObjOf("text", "30"),
	}
	answer := displayText("378 orders are late of 4,012.\n\n```neko_value\n{\"minutes_saved\": 30}\n```")
	if got := unverifiedFigures(reported, answer); !reflect.DeepEqual(got, []string{"4,012"}) {
		t.Fatalf("unverified: %v", got)
	}
	if got := unverifiedFigures(nil, answer); got != nil {
		t.Fatalf("no report: %v", got)
	}
}
