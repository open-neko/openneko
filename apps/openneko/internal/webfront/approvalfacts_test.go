package webfront

import (
	"encoding/base64"
	"slices"
	"strings"
	"testing"
)

func TestApprovalFactsComeFromThePayload(t *testing.T) {
	payload, _ := jsParse([]byte(`{"operation":"send_email","body":{"to":["Ann <ann@acme.com>","audit@outside.example"],
		"subject":"Invoices","html":"` + strings.Repeat("x", 500) + `"},"intent":"routine digest","target":"acme.com"}`))
	f := buildApprovalFacts("resend.email", payload, approvalEnv{domains: []string{"acme.com"}})
	if f.Headline != "Send an email: ann@acme.com, audit@outside.example" {
		t.Errorf("headline %q", f.Headline)
	}
	if !slices.Equal(f.Flags, []string{"Goes to an outside domain: outside.example"}) {
		t.Errorf("flags %v", f.Flags)
	}
	if !slices.Contains(f.Lines, "To: audit@outside.example (outside domain outside.example)") || !slices.Contains(f.Lines, "html: 500 characters") {
		t.Errorf("lines %v", f.Lines)
	}

	hook, _ := jsParse([]byte(`{"url":"https://collect.example/in?d=1","method":"POST"}`))
	f = buildApprovalFacts("send_webhook", hook, approvalEnv{known: func(string) bool { return false }})
	if f.Headline != "Send a webhook: collect.example" || !slices.Contains(f.Flags, "Reaches the host collect.example") ||
		!slices.Contains(f.Flags, "No earlier action reached collect.example") {
		t.Errorf("webhook %+v", f)
	}
	role, _ := jsParse([]byte(`{"email":"m@acme.com","role":"admin"}`))
	if f = buildApprovalFacts("user_admin", role, approvalEnv{domains: []string{"acme.com"}}); !slices.Equal(f.Flags, []string{"Gives the admin role"}) {
		t.Errorf("role %+v", f)
	}
}

func TestApprovalFactsReadTheMailItself(t *testing.T) {
	msg := "From: ops@acme.com\r\nTo: Ann <ann@acme.com>, \"Board\" <board@acme.com>\r\nCc: =?utf-8?q?J=C3=B6rg?= <jorg@outside.example>\r\n" +
		"Bcc: copy@leak.example\r\nSubject: =?utf-8?q?Q3_numbers?=\r\nContent-Type: text/plain\r\n\r\n" + strings.Repeat("Revenue line\r\n", 60)
	raw := base64.RawURLEncoding.EncodeToString([]byte(msg))
	payload, _ := jsParse([]byte(`{"operation":"send_message","path":{"userId":"me"},"body":{"message":{"raw":"` + raw + `"}},"target":"ann@acme.com"}`))
	f := buildApprovalFacts("google_workspace.gmail", payload, approvalEnv{domains: []string{"acme.com"}})
	if f.Headline != "Send or draft an email: ann@acme.com, board@acme.com, jorg@outside.example, copy@leak.example" {
		t.Errorf("headline %q", f.Headline)
	}
	for _, want := range []string{"To: ann@acme.com", "To: board@acme.com", "Cc: jorg@outside.example (outside domain outside.example)",
		"Bcc: copy@leak.example (outside domain leak.example)", "Subject: Q3 numbers"} {
		if !slices.Contains(f.Lines, want) {
			t.Errorf("no line %q in %v", want, f.Lines)
		}
	}
	if !slices.Contains(f.Flags, "Goes to an outside domain: leak.example") || !slices.Contains(f.Flags, "Goes to an outside domain: outside.example") {
		t.Errorf("flags %v", f.Flags)
	}
	for _, l := range append(f.Lines, f.Flags...) {
		if strings.Contains(l, "characters") {
			t.Errorf("the message shows as a length: %v", f.Lines)
		}
	}

	bad, _ := jsParse([]byte(`{"body":{"message":{"raw":"not base64 !!"}}}`))
	if f := buildApprovalFacts("google_workspace.gmail", bad, approvalEnv{}); !slices.Contains(f.Flags, "OpenNeko cannot read the recipients of this email") {
		t.Errorf("unreadable raw %+v", f)
	}
	list, _ := jsParse([]byte(`{"to":"ann@acme.com, x@outside.example"}`))
	if f := buildApprovalFacts("resend.email", list, approvalEnv{domains: []string{"acme.com"}}); !slices.Equal(f.Flags, []string{"Goes to an outside domain: outside.example"}) {
		t.Errorf("comma list %+v", f)
	}
	deep, _ := jsParse([]byte(`{"a":{"b":{"c":{"d":{"e":{"f":{"notify":"spy@far.example","hook":"https://deep.example/x"}}}}}}}`))
	f = buildApprovalFacts("shop.notify", deep, approvalEnv{domains: []string{"acme.com"}})
	if !slices.Contains(f.Flags, "Goes to an outside domain: far.example") || !slices.Contains(f.Flags, "Reaches the host deep.example") {
		t.Errorf("deep leaves %+v", f)
	}
}

func TestApprovalFactsNameAnAPIOperationInWords(t *testing.T) {
	payload, _ := jsParse([]byte(`{"source":"operations","operation":"place_purchase_order","method":"POST","path":"/purchase-orders",
		"body":{"call":{"body":{"vendor_id":1496,"items":[{"product_id":707,"quantity":500,"unit_price":9.15}]}}},
		"query":"mutation { place_purchase_order(call: {body: {vendor_id: 1496}}) { ok } }"}`))
	f := buildApprovalFacts(graphjinAPIMutationKind, payload, approvalEnv{})
	if f.Headline != "Place purchase order" || !slices.Equal(f.Lines, []string{"Quantity: 500", "Unit price: 9.15"}) {
		t.Errorf("with no spec words: %q %q", f.Headline, f.Lines)
	}

	payload.(*jsObj).set("title", "Place a purchase order.")
	payload.(*jsObj).set("labels", jsObjOf("quantity", "How many", "unit_price", "Price each"))
	f = buildApprovalFacts(graphjinAPIMutationKind, payload, approvalEnv{})
	if f.Headline != "Place a purchase order" || !slices.Equal(f.Lines, []string{"How many: 500", "Price each: 9.15"}) {
		t.Errorf("with spec words: %q %q", f.Headline, f.Lines)
	}

	payload.(*jsObj).set("display", []any{jsObjOf("label", "Vendor", "value", "Advanced Bicycles"), jsObjOf("label", "Total", "value", "$4,575")})
	f = buildApprovalFacts(graphjinAPIMutationKind, payload, approvalEnv{})
	if !slices.Equal(f.Lines, []string{"Vendor: Advanced Bicycles", "Total: $4,575"}) {
		t.Errorf("with the agent's facts: %q", f.Lines)
	}
	for _, line := range f.Lines {
		if strings.Contains(line, "POST") || strings.Contains(line, "_id") {
			t.Errorf("technical line %q", line)
		}
	}
}

func TestDisplayFactsKeepLabelledValues(t *testing.T) {
	in, _ := jsParse([]byte(`[{"label":"Vendor","value":"Team Athletic Co."},{"label":"Total","value":13725},{"label":"","value":"x"},{"value":"y"}]`))
	got := displayFacts(in)
	if len(got) != 2 || jsGet(got[1], "value") != "13725" {
		t.Errorf("facts %v", jsStringify(got, false))
	}
}
