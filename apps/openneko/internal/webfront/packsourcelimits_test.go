package webfront

import (
	"fmt"
	"slices"
	"testing"
)

func TestPackSourceLimitsFollowTheDeclaredSource(t *testing.T) {
	limits, err := packDatabaseSourceLimits(magentoTestBundle(t))
	if err != nil {
		t.Fatal(err)
	}
	prefix, err := limits.prefix(map[string]any{"magento.table_prefix": "m2_"})
	if err != nil || prefix != "m2_" {
		t.Fatalf("prefix %q %v", prefix, err)
	}
	available, blocked := limits.split(prefix, []string{"m2_sales_order", "m2_sales_order_payment", "m2_admin_user", "m2_customer_entity", "sales_order"})
	if !slices.Equal(available, []string{"sales_order", "sales_order_payment", "customer_entity"}) {
		t.Errorf("available %v", available)
	}
	if !slices.Equal(blocked, []string{"m2_admin_user", "sales_order"}) {
		t.Errorf("blocked %v", blocked)
	}
	got := map[string]string{}
	for _, table := range limits.graphjinTables(prefix, available) {
		m := table.(map[string]any)
		got[m["table"].(string)] = fmt.Sprint(m["blocklist"])
	}
	want := map[string]string{
		"m2_sales_order":         "[protect_code]",
		"m2_customer_entity":     "[password_hash rp_token rp_token_created_at confirmation]",
		"m2_sales_order_payment": "[additional_data additional_information cc_number_enc cc_secure_verify cc_debug_request_body cc_debug_response_body cc_debug_response_serialized echeck_routing_number]",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("tables\n got %v\nwant %v", got, want)
	}

	limits.blockedColumns = append(limits.blockedColumns, "token")
	if cols := limits.columnsBlockedOn("store"); !slices.Equal(cols, []string{"token"}) {
		t.Errorf("a bare column is blocked on every table: %v", cols)
	}
	if _, err := (&packSourceLimits{tablePrefix: "{{missing}}"}).prefix(map[string]any{}); err == nil {
		t.Error("a missing prefix input is an error")
	}
}
