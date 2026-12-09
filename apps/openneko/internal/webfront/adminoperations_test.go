package webfront

import "testing"

func TestAPIOperationsShowWhoMayCallEachWrite(t *testing.T) {
	document := `openapi: 3.0.0
paths:
  /orders:
    get: {operationId: listOrders, summary: List the orders}
    post: {operationId: createOrder}
  /orders/{id}:
    delete: {operationId: deleteOrder}
    patch: {operationId: changeOrder}
    put: {summary: no id}
`
	settings := jsObjOf(
		"createOrder", jsObjOf("expose_mutation", true, "allowed_roles", []any{"admin"}),
		"changeOrder", jsObjOf("expose_mutation", true, "allowed_roles", []any{"admin", "member"}),
		"deleteOrder", jsObjOf("expose_mutation", false, "allowed_roles", []any{"admin"}))
	got := apiOperations("shop", document, settings)
	want := []apiOperationView{
		{Spec: "shop", Operation: "listOrders", Method: "GET", Path: "/orders", Summary: "List the orders", Access: "everyone"},
		{Spec: "shop", Operation: "createOrder", Method: "POST", Path: "/orders", Write: true, Access: "admins"},
		{Spec: "shop", Operation: "changeOrder", Method: "PATCH", Path: "/orders/{id}", Write: true, Access: "everyone"},
		{Spec: "shop", Operation: "deleteOrder", Method: "DELETE", Path: "/orders/{id}", Write: true, Access: "blocked"},
	}
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: got %+v, want %+v", i, got[i], want[i])
		}
	}
	if fresh := apiOperations("shop", document, nil); fresh[1].Access != "blocked" {
		t.Fatalf("%+v", fresh[1])
	}
}

func TestTableAccessLeavesOutOperationsAndFiles(t *testing.T) {
	got := realTables([]catalogTableColumns{
		{Schema: "public", Table: "orders"},
		{Schema: "public", Table: "org_1_parts_list_items"},
		{Schema: "public", Table: "Price_Sheets"},
		{Schema: "public", Table: "org_1_parts_history"},
	}, []string{"org_1_parts_list_items", "price_sheets"})
	if len(got) != 2 || got[0].Table != "orders" || got[1].Table != "org_1_parts_history" {
		t.Fatalf("%+v", got)
	}
}
