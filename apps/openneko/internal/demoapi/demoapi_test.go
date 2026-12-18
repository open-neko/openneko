package demoapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"gopkg.in/yaml.v3"

	"github.com/open-neko/neko/apps/openneko/internal/testpg"
)

// fixture is a small part of the AdventureWorks schema, with the columns
// and checks that the operations touch.
const fixture = `
create schema purchasing; create schema production; create schema sales; create schema person; create schema humanresources;
create table humanresources.employee (businessentityid int primary key, jobtitle varchar(50) not null, currentflag boolean not null default true);
create table person.person (businessentityid int primary key, firstname text not null, lastname text not null);
create table person.emailaddress (businessentityid int not null, emailaddressid serial, emailaddress varchar(50));
create table sales.store (businessentityid int primary key, name text not null);
create table sales.customer (customerid serial primary key, personid int, storeid int);
create table sales.salesorderheader (salesorderid serial primary key, orderdate timestamp not null, duedate timestamp not null,
  shipdate timestamp, status smallint not null default 1, customerid int not null, modifieddate timestamp not null default now(),
  constraint "CK_SalesOrderHeader_DueDate" check (duedate >= orderdate));
create table production.product (productid serial primary key, name text not null, makeflag boolean not null default true);
create table production.location (locationid serial primary key, name text not null);
create table production.productinventory (productid int not null, locationid smallint not null, shelf varchar(10) not null,
  bin smallint not null, quantity smallint not null default 0, modifieddate timestamp not null default now(), primary key (productid, locationid));
create table production.workorder (workorderid serial not null, productid int not null, orderqty int not null, scrappedqty smallint not null,
  startdate timestamp not null, enddate timestamp, duedate timestamp not null, scrapreasonid smallint, modifieddate timestamp not null default now(),
  check (orderqty > 0));
create table purchasing.vendor (businessentityid int primary key, name text not null, activeflag boolean not null default true);
create table purchasing.shipmethod (shipmethodid serial primary key, name text not null);
create table purchasing.productvendor (productid int not null, businessentityid int not null, averageleadtime int not null,
  standardprice numeric not null, primary key (productid, businessentityid));
create table purchasing.purchaseorderheader (purchaseorderid serial not null, revisionnumber smallint not null default 0,
  status smallint not null default 1, employeeid int not null, vendorid int not null, shipmethodid int not null,
  orderdate timestamp not null default now(), shipdate timestamp, subtotal numeric not null default 0, taxamt numeric not null default 0,
  freight numeric not null default 0, modifieddate timestamp not null default now(), check (status between 1 and 4));
create table purchasing.purchaseorderdetail (purchaseorderid int not null, purchaseorderdetailid serial not null, duedate timestamp not null,
  orderqty smallint not null, productid int not null, unitprice numeric not null, receivedqty decimal(8,2) not null,
  rejectedqty decimal(8,2) not null, modifieddate timestamp not null default now(), check (orderqty > 0));

insert into humanresources.employee values (250, 'Purchasing Manager', true), (258, 'Buyer', true), (261, 'Buyer', true);
insert into person.person values (1, 'Ana', 'Ruiz'), (2, 'Ben', 'Okafor');
insert into person.emailaddress (businessentityid, emailaddress) values (1, 'ana0@adventure-works.com');
insert into sales.store values (900, 'Bike World');
insert into sales.customer (customerid, personid, storeid) values (11000, 1, null), (11001, 2, 900);
insert into sales.salesorderheader (salesorderid, orderdate, duedate, customerid) values
  (43659, '2026-12-01', '2026-12-13', 11000), (43660, '2026-12-02', '2026-12-14', 11001);
insert into production.product (productid, name, makeflag) values (707, 'Sport-100 Helmet, Red', false), (749, 'Road-150 Red, 62', true);
insert into production.location (locationid, name) values (1, 'Tool Crib'), (6, 'Miscellaneous Storage'), (60, 'Finished Goods Storage');
insert into production.productinventory (productid, locationid, shelf, bin, quantity) values (707, 6, 'A', 1, 300), (707, 60, 'B', 2, 10);
insert into production.workorder values (72591, 749, 4, 0, '2026-11-01', null, '2026-11-12', null, now());
insert into purchasing.vendor values (1496, 'Advanced Bicycles', true), (1500, 'Morgan Bike Accessories', false), (1504, 'Silent Bikes', true);
insert into purchasing.shipmethod (shipmethodid, name) values (1, 'XRQ - TRUCK GROUND'), (3, 'OVERSEAS - DELUXE');
insert into purchasing.productvendor values (707, 1496, 17, 9.15);
insert into purchasing.purchaseorderheader (purchaseorderid, employeeid, vendorid, shipmethodid, orderdate) values (4012, 261, 1496, 3, '2026-11-20');
insert into purchasing.purchaseorderdetail (purchaseorderid, purchaseorderdetailid, duedate, orderqty, productid, unitprice, receivedqty, rejectedqty)
  values (4012, 8845, '2026-12-07', 100, 707, 9.15, 0, 0);
`

var today = time.Date(2026, 12, 18, 15, 4, 5, 0, time.UTC)

func testServer(t *testing.T) (*pgxpool.Pool, http.Handler) {
	t.Helper()
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, testpg.Database(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, fixture); err != nil {
		t.Fatal(err)
	}
	if err := EnsureSchema(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err := EnsureSchema(ctx, pool); err != nil {
		t.Fatalf("a second schema run failed: %v", err)
	}
	return pool, (&Server{DB: pool, Now: func() time.Time { return today }}).Handler()
}

func call(t *testing.T, h http.Handler, path, body string) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s gave no JSON: %q", path, rec.Body.String())
	}
	return rec.Code, out
}

func one[T any](t *testing.T, pool *pgxpool.Pool, query string, args ...any) T {
	t.Helper()
	var v T
	if err := pool.QueryRow(context.Background(), query, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return v
}

func TestPlacePurchaseOrderWritesAPendingOrder(t *testing.T) {
	pool, h := testServer(t)
	code, out := call(t, h, "/purchase-orders", `{"vendor_id": 1496, "items": [{"product_id": 707, "quantity": 500}, {"product_id": 749, "quantity": 2, "unit_price": 1000}]}`)
	if code != http.StatusCreated {
		t.Fatalf("status %d: %v", code, out)
	}
	if out["purchase_order_id"] != float64(4013) || out["status"] != "pending" || out["buyer_employee_id"] != float64(261) {
		t.Fatalf("the order is %v", out)
	}
	if msg, _ := out["message"].(string); !strings.HasPrefix(msg, "Purchase order 4013 placed with ") {
		t.Fatalf("the message is %q", msg)
	}
	if out["subtotal"] != 6575.0 || out["tax"] != 526.0 || out["freight"] != 164.38 || out["total_due"] != 7265.38 {
		t.Fatalf("the sums are %v", out)
	}
	lines := out["lines"].([]any)
	first := lines[0].(map[string]any)
	if first["unit_price"] != 9.15 || first["due_date"] != "2027-01-04" || first["product_name"] != "Sport-100 Helmet, Red" || first["line_id"] != float64(8846) {
		t.Fatalf("the first line is %v", first)
	}
	if got := one[int](t, pool, `select count(*) from purchasing.purchaseorderdetail where purchaseorderid = 4013`); got != 2 {
		t.Fatalf("the order has %d lines", got)
	}
	if got := one[int](t, pool, `select status from purchasing.purchaseorderheader where purchaseorderid = 4013 and shipmethodid = 3 and employeeid = 261`); got != 1 {
		t.Fatalf("the order status is %d", got)
	}
	code, out = call(t, h, "/purchase-orders", `{"vendor_id": 1496, "items": [{"product_id": 707, "quantity": 1}]}`)
	if code != http.StatusCreated || out["purchase_order_id"] != float64(4014) {
		t.Fatalf("the second order: %d %v", code, out)
	}
}

func TestPurchaseOrderRefusals(t *testing.T) {
	pool, h := testServer(t)
	for _, c := range []struct {
		body string
		code int
		want string
	}{
		{`{"vendor_id": 9, "items": [{"product_id": 707, "quantity": 1}]}`, 404, "vendor 9 does not exist"},
		{`{"vendor_id": 1500, "items": [{"product_id": 707, "quantity": 1}]}`, 422, "is not active"},
		{`{"vendor_id": 1496, "items": [{"product_id": 1, "quantity": 1}]}`, 404, "product 1 does not exist"},
		{`{"vendor_id": 1496, "items": [{"product_id": 749, "quantity": 1}]}`, 422, "has no price for product 749"},
		{`{"vendor_id": 1496, "items": [{"product_id": 707, "quantity": 0}]}`, 400, "quantity must be between"},
		{`{"vendor_id": 1496, "items": []}`, 400, "items must hold"},
		{`{"vendor_id": 1496, "items": [{"product_id": 707, "quantity": 1}], "buyer_employee_id": 5}`, 404, "employee 5 does not exist"},
		{`{"vendor_id": 1496, "items": [{"product_id": 707, "quantity": 1}], "ship_method_id": 9}`, 404, "ship method 9 does not exist"},
		{`{"vendor_id": 1496, "items": [{"product_id": 707, "quantity": 1, "due_date": "2026-01-01"}]}`, 422, "before the order date"},
		{`{"vendor_id": 1496, "items": [{"product_id": 707, "quantity": 1}], "colour": "red"}`, 400, "does not fit"},
		{`not json`, 400, "one JSON object"},
	} {
		code, out := call(t, h, "/purchase-orders", c.body)
		if code != c.code || !strings.Contains(out["error"].(string), c.want) {
			t.Errorf("%s: %d %v", c.body, code, out)
		}
	}
	if got := one[int](t, pool, `select count(*) from purchasing.purchaseorderheader`); got != 1 {
		t.Fatalf("a refused call wrote an order: %d orders", got)
	}
}

func TestPurchaseOrderTakesABuyerWhenTheVendorHasNoOrder(t *testing.T) {
	_, h := testServer(t)
	code, out := call(t, h, "/purchase-orders", `{"vendor_id": 1504, "items": [{"product_id": 707, "quantity": 3, "unit_price": 8}]}`)
	if code != http.StatusCreated || out["buyer_employee_id"] != float64(258) {
		t.Fatalf("%d %v", code, out)
	}
}

func TestCreateWorkOrder(t *testing.T) {
	pool, h := testServer(t)
	code, out := call(t, h, "/work-orders", `{"product_id": 749, "quantity": 40, "due_date": "2026-12-30"}`)
	if code != http.StatusCreated || out["work_order_id"] != float64(72592) || out["start_date"] != "2026-12-18" || out["due_date"] != "2026-12-30" {
		t.Fatalf("%d %v", code, out)
	}
	if got := one[int](t, pool, `select orderqty from production.workorder where workorderid = 72592 and productid = 749`); got != 40 {
		t.Fatalf("the work order holds %d", got)
	}
	code, out = call(t, h, "/work-orders", `{"product_id": 707, "quantity": 5}`)
	if code != 422 || !strings.Contains(out["error"].(string), "bought, not made") || !strings.HasPrefix(out["message"].(string), "Product ") {
		t.Fatalf("%d %v", code, out)
	}
	code, _ = call(t, h, "/work-orders", `{"product_id": 749, "quantity": 5, "start_date": "2026-12-20", "due_date": "2026-12-19"}`)
	if code != 422 {
		t.Fatalf("a due date before the start passed: %d", code)
	}
}

func TestTransferStockMovesInventory(t *testing.T) {
	pool, h := testServer(t)
	code, out := call(t, h, "/stock-transfers", `{"product_id": 707, "from_location_id": 6, "to_location_id": 60, "quantity": 120, "note": "refill the store"}`)
	if code != http.StatusCreated || out["from_quantity_after"] != float64(180) || out["to_quantity_after"] != float64(130) || out["to_location"] != "Finished Goods Storage" {
		t.Fatalf("%d %v", code, out)
	}
	code, out = call(t, h, "/stock-transfers", `{"product_id": 707, "from_location_id": 6, "to_location_id": 1, "quantity": 30}`)
	if code != http.StatusCreated || out["to_quantity_after"] != float64(30) {
		t.Fatalf("a move to a new location: %d %v", code, out)
	}
	if got := one[int](t, pool, `select sum(quantity) from production.productinventory where productid = 707`); got != 310 {
		t.Fatalf("the total stock changed to %d", got)
	}
	if got := one[int](t, pool, `select count(*) from demo_ops.stock_transfer`); got != 2 {
		t.Fatalf("the log holds %d transfers", got)
	}
	code, out = call(t, h, "/stock-transfers", `{"product_id": 707, "from_location_id": 6, "to_location_id": 60, "quantity": 1000}`)
	if code != http.StatusConflict || !strings.Contains(out["error"].(string), "holds only 150") {
		t.Fatalf("%d %v", code, out)
	}
	code, _ = call(t, h, "/stock-transfers", `{"product_id": 707, "from_location_id": 6, "to_location_id": 99, "quantity": 1}`)
	if code != http.StatusNotFound {
		t.Fatalf("an unknown location gave %d", code)
	}
	code, _ = call(t, h, "/stock-transfers", `{"product_id": 707, "from_location_id": 6, "to_location_id": 6, "quantity": 1}`)
	if code != http.StatusBadRequest {
		t.Fatalf("a move to the same location gave %d", code)
	}
}

func TestSendCustomerMessageGoesToTheOutbox(t *testing.T) {
	pool, h := testServer(t)
	code, out := call(t, h, "/customer-messages", `{"sales_order_id": 43659, "subject": "Your order ships later", "body": "Sorry. It ships on 22 December.", "new_ship_date": "2026-12-22"}`)
	if code != http.StatusCreated || out["recipient"] != "ana0@adventure-works.com" || out["recipient_name"] != "Ana Ruiz" || out["new_ship_date"] != "2026-12-22" {
		t.Fatalf("%d %v", code, out)
	}
	if got := one[time.Time](t, pool, `select duedate from sales.salesorderheader where salesorderid = 43659`); !got.Equal(time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("the due date is %s", got)
	}
	if got := one[string](t, pool, `select kind || ' ' || recipient from demo_ops.sent_message`); got != "customer_email ana0@adventure-works.com" {
		t.Fatalf("the outbox holds %q", got)
	}
	code, out = call(t, h, "/customer-messages", `{"sales_order_id": 43660, "subject": "x", "body": "y"}`)
	if code != 422 || !strings.Contains(out["error"].(string), "no email address") {
		t.Fatalf("%d %v", code, out)
	}
	code, _ = call(t, h, "/customer-messages", `{"sales_order_id": 1, "subject": "x", "body": "y"}`)
	if code != http.StatusNotFound {
		t.Fatalf("an unknown order gave %d", code)
	}
	code, _ = call(t, h, "/customer-messages", `{"sales_order_id": 43659, "subject": "x", "body": "y", "new_ship_date": "2026-11-01"}`)
	if code != 422 {
		t.Fatalf("a ship date before the order gave %d", code)
	}
}

func TestSendTeamAlert(t *testing.T) {
	pool, h := testServer(t)
	code, out := call(t, h, "/team-alerts", `{"channel": "#revenue-alerts", "message": "Northwest fell to 40% of its baseline."}`)
	if code != http.StatusCreated || out["recipient"] != "#revenue-alerts" || out["kind"] != "team_alert" {
		t.Fatalf("%d %v", code, out)
	}
	if got := one[int](t, pool, `select count(*) from demo_ops.sent_message where kind = 'team_alert'`); got != 1 {
		t.Fatalf("the outbox holds %d alerts", got)
	}
	if code, _ := call(t, h, "/team-alerts", `{"channel": " ", "message": "x"}`); code != http.StatusBadRequest {
		t.Fatalf("an empty channel gave %d", code)
	}
}

func TestSpecNamesEachRoute(t *testing.T) {
	var doc struct {
		Paths map[string]map[string]struct {
			OperationID string `yaml:"operationId"`
		} `yaml:"paths"`
	}
	if err := yaml.Unmarshal([]byte(Spec), &doc); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for path, methods := range doc.Paths {
		for method, op := range methods {
			ids = append(ids, op.OperationID)
			rec := httptest.NewRecorder()
			(&Server{}).Handler().ServeHTTP(rec, httptest.NewRequest(strings.ToUpper(method), path, strings.NewReader("{")))
			if rec.Code != http.StatusBadRequest {
				t.Errorf("%s %s has no route: %d", method, path, rec.Code)
			}
		}
	}
	if len(ids) != len(Operations) {
		t.Fatalf("the spec has %v, Operations has %v", ids, Operations)
	}
	for _, id := range Operations {
		if !strings.Contains(strings.Join(ids, " "), id) {
			t.Errorf("the spec has no operation %s", id)
		}
	}
}
