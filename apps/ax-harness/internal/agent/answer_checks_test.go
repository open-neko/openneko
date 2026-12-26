package agent

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	ax "github.com/ax-llm/ax/packages/go"
)

func finalResult(args ...ax.Value) ax.Value {
	return map[string]ax.Value{"completion_payload": map[string]ax.Value{"type": "final", "args": args}}
}

func TestAnswerChecksRefuseATypedFigure(t *testing.T) {
	c := &answerChecks{}
	c.observeTool("mcp_neko_files_search", "read", `{"q":"late"}`, json.RawMessage(`{"rows":[{"late":378}]}`))
	typed := `final("Late orders", {late: 378, over: 99})`
	reason := c.refuseFinal(typed, finalResult("Late orders", map[string]ax.Value{"late": 378, "over": 99}))
	if !strings.Contains(reason, "typed into your code") || !strings.Contains(reason, "99") || strings.Contains(reason, "378") {
		t.Fatalf("reason: %q", reason)
	}
	computed := `final("Late orders", {late: rows[0].late, over: rows[0].late - goal})`
	if reason := c.refuseFinal(computed, finalResult("Late orders", map[string]ax.Value{"late": 378, "over": 99})); reason != "" {
		t.Fatalf("a computed figure was refused: %q", reason)
	}
	idle := &answerChecks{}
	idle.observeTool("mcp_neko_ui_render_cards", "write", `{}`, json.RawMessage(`{"ok":true}`))
	if reason := idle.refuseFinal(typed, finalResult("x", map[string]ax.Value{"over": 99})); reason != "" {
		t.Fatalf("a turn that read nothing was refused: %q", reason)
	}
	if f, u := idle.report("We need 99 more."); f != nil || u != nil {
		t.Fatalf("a turn that read nothing was reported: %v %v", f, u)
	}
	for range typedFigureRefusals {
		c.refuseFinal(typed, finalResult("x", map[string]ax.Value{"over": 99}))
	}
	if reason := c.refuseFinal(typed, finalResult("x", map[string]ax.Value{"over": 99})); reason != "" {
		t.Fatalf("the run was sent back without end: %q", reason)
	}
}

func TestAnswerChecksWantTheDatabaseToCompute(t *testing.T) {
	const tool = "mcp_neko_graphjin_execute_graphql"
	rows := json.RawMessage(`{"data":{"orders":[{"id":1},{"id":2}]}}`)
	final := finalResult("Orders", map[string]ax.Value{})

	c := &answerChecks{question: "how many late POs does Comfort Road Bicycles have?"}
	c.observeTool(tool, "read", `{"query":"{ orders(limit: 500, order_by: {id: asc}) { id } }"}`, rows)
	if reason := c.refuseFinal(`final()`, final); !strings.Contains(reason, "count_<column>") {
		t.Fatalf("a count from rows passed: %q", reason)
	}
	if reason := c.refuseFinal(`final()`, final); reason != "" {
		t.Fatalf("the run was sent back twice: %q", reason)
	}

	c = &answerChecks{question: "how many late POs does Comfort Road Bicycles have?"}
	c.observeTool(tool, "read", `{"query":"{ orders { count_id } }"}`, json.RawMessage(`{"data":{"orders":[{"count_id":11}]}}`))
	if reason := c.refuseFinal(`final()`, final); reason != "" {
		t.Fatalf("an aggregate was refused: %q", reason)
	}

	c = &answerChecks{question: "what are the latest five orders?"}
	c.observeTool(tool, "read", `{"query":"{ orders(limit: 5, order_by: {id: desc}) { id } }"}`, rows)
	if reason := c.refuseFinal(`final()`, final); reason != "" {
		t.Fatalf("ranked rows were refused: %q", reason)
	}

	c = &answerChecks{question: "how many routines do I have?"}
	c.observeTool("mcp_neko_workflow_builder_list", "read", `{}`, json.RawMessage(`{"workflows":[{"id":1}]}`))
	if reason := c.refuseFinal(`final()`, final); reason != "" {
		t.Fatalf("a turn with no row read was refused: %q", reason)
	}
}

func TestAnswerChecksNameUnknownFields(t *testing.T) {
	c := &answerChecks{}
	c.addEvidence("Which vendors are late?")
	c.observeTool("mcp_neko_graphjin_execute_graphql", "read", `{"query":"{ purchaseorderheader { vendorid count_purchaseorderid } }"}`, json.RawMessage(`{"data":{}}`))
	got := c.unknownFields("I read count_purchaseorderid and open_risk_count for each vendor. ```neko_cards\n{\"chartColumn\": \"Late\"}\n```")
	if !reflect.DeepEqual(got, []string{"open_risk_count"}) {
		t.Fatalf("unknown fields: %v", got)
	}
}
