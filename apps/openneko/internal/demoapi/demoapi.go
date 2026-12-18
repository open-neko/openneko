// Package demoapi is the operations system of the AdventureWorks demo. It
// takes plain JSON calls, writes them into the AdventureWorks database and
// keeps messages in a demo outbox there. It sends nothing out of the stack.
package demoapi

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Spec is the OpenAPI document of the API.
//
//go:embed openapi.yaml
var Spec string

// SourceName is the name of the API source that the demo registers.
const SourceName = "operations"

// Operations are the operation ids of Spec, in the order of the paths.
var Operations = []string{"place_purchase_order", "create_work_order", "transfer_stock", "send_customer_message", "send_team_alert"}

// Schema is the schema of the demo outbox and the transfer log.
const Schema = "demo_ops"

const schemaSQL = `
create schema if not exists demo_ops;
create table if not exists demo_ops.sent_message (
	message_id serial primary key,
	kind text not null check (kind in ('customer_email', 'team_alert')),
	recipient text not null,
	recipient_name text,
	subject text,
	body text not null,
	sales_order_id int,
	new_ship_date date,
	sent_at timestamptz not null default now()
);
comment on table demo_ops.sent_message is 'Demo outbox: customer emails and team alerts that the operations API sent. They stay in this database.';
create table if not exists demo_ops.stock_transfer (
	transfer_id serial primary key,
	product_id int not null,
	from_location_id smallint not null,
	to_location_id smallint not null,
	quantity int not null check (quantity > 0),
	note text,
	transferred_at timestamptz not null default now()
);
comment on table demo_ops.stock_transfer is 'Stock moves between locations that the operations API made.';
`

// EnsureSchema makes the demo outbox and the transfer log.
func EnsureSchema(ctx context.Context, db interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}) error {
	_, err := db.Exec(ctx, schemaSQL)
	return err
}

// Server answers the calls of the API.
type Server struct {
	DB  *pgxpool.Pool
	Now func() time.Time
}

// Handler routes the calls.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /openapi.yaml", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/yaml")
		_, _ = w.Write([]byte(Spec))
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := s.DB.Ping(r.Context()); err != nil {
			reply(w, http.StatusServiceUnavailable, map[string]any{"error": "the AdventureWorks database does not answer"})
			return
		}
		reply(w, http.StatusOK, map[string]any{"ok": true})
	})
	mux.HandleFunc("POST /purchase-orders", s.handle(s.placePurchaseOrder))
	mux.HandleFunc("POST /work-orders", s.handle(s.createWorkOrder))
	mux.HandleFunc("POST /stock-transfers", s.handle(s.transferStock))
	mux.HandleFunc("POST /customer-messages", s.handle(s.sendCustomerMessage))
	mux.HandleFunc("POST /team-alerts", s.handle(s.sendTeamAlert))
	return mux
}

// apiError is a refusal with its HTTP status.
type apiError struct {
	status int
	msg    string
}

func (e *apiError) Error() string { return e.msg }

func refuse(status int, format string, args ...any) error {
	return &apiError{status, fmt.Sprintf(format, args...)}
}

// sentence gives a refusal as a sentence for a person.
func sentence(msg string) string {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return msg
	}
	if strings.HasSuffix(msg, ".") {
		return strings.ToUpper(msg[:1]) + msg[1:]
	}
	return strings.ToUpper(msg[:1]) + msg[1:] + "."
}

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func (s *Server) handle(op func(context.Context, pgx.Tx, json.RawMessage) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var raw json.RawMessage
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
		if err := dec.Decode(&raw); err != nil {
			reply(w, http.StatusBadRequest, map[string]any{"error": "the body must be one JSON object", "message": "The request was not complete."})
			return
		}
		var out any
		err := pgx.BeginFunc(r.Context(), s.DB, func(tx pgx.Tx) error {
			var err error
			out, err = op(r.Context(), tx, raw)
			return err
		})
		var refusal *apiError
		switch {
		case errors.As(err, &refusal):
			reply(w, refusal.status, map[string]any{"error": refusal.msg, "message": sentence(refusal.msg)})
		case err != nil:
			reply(w, http.StatusInternalServerError, map[string]any{"error": "the operation failed: " + err.Error(), "message": "The operations system had a problem. Try again later."})
		default:
			reply(w, http.StatusCreated, out)
		}
	}
}

func decode(raw json.RawMessage, into any) error {
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		return refuse(http.StatusBadRequest, "the body does not fit the operation: %v", err)
	}
	return nil
}

// day reads an optional date as YYYY-MM-DD.
func day(field string, value *string) (*time.Time, error) {
	if value == nil || strings.TrimSpace(*value) == "" {
		return nil, nil
	}
	d, err := time.Parse(time.DateOnly, strings.TrimSpace(*value))
	if err != nil {
		return nil, refuse(http.StatusBadRequest, "%s must be a date as YYYY-MM-DD", field)
	}
	return &d, nil
}

func midnight(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func cents(v float64) float64 { return math.Round(v*100) / 100 }

func dateText(t time.Time) string { return t.Format(time.DateOnly) }

// nextID takes the next free id of a table that the CSV load filled with
// no sequence update. The table lock keeps two calls apart.
func nextID(ctx context.Context, tx pgx.Tx, table, column string) (int, error) {
	if _, err := tx.Exec(ctx, "lock table "+table+" in share row exclusive mode"); err != nil {
		return 0, err
	}
	var id int
	err := tx.QueryRow(ctx, "select coalesce(max("+column+"), 0) + 1 from "+table).Scan(&id)
	return id, err
}

func positive(field string, v int, max int) error {
	if v < 1 || v > max {
		return refuse(http.StatusBadRequest, "%s must be between 1 and %d", field, max)
	}
	return nil
}

func productName(ctx context.Context, tx pgx.Tx, id int) (string, bool, error) {
	var name string
	var made bool
	err := tx.QueryRow(ctx, `select name, makeflag from production.product where productid = $1`, id).Scan(&name, &made)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, refuse(http.StatusNotFound, "product %d does not exist", id)
	}
	return name, made, err
}

type purchaseOrderIn struct {
	VendorID int `json:"vendor_id"`
	Items    []struct {
		ProductID int      `json:"product_id"`
		Quantity  int      `json:"quantity"`
		UnitPrice *float64 `json:"unit_price"`
		DueDate   *string  `json:"due_date"`
	} `json:"items"`
	BuyerEmployeeID *int `json:"buyer_employee_id"`
	ShipMethodID    *int `json:"ship_method_id"`
}

func (s *Server) placePurchaseOrder(ctx context.Context, tx pgx.Tx, raw json.RawMessage) (any, error) {
	var in purchaseOrderIn
	if err := decode(raw, &in); err != nil {
		return nil, err
	}
	if in.VendorID == 0 {
		return nil, refuse(http.StatusBadRequest, "vendor_id is required")
	}
	if len(in.Items) == 0 || len(in.Items) > 50 {
		return nil, refuse(http.StatusBadRequest, "items must hold 1 to 50 lines")
	}
	var vendor string
	var active bool
	err := tx.QueryRow(ctx, `select name, activeflag from purchasing.vendor where businessentityid = $1`, in.VendorID).Scan(&vendor, &active)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, refuse(http.StatusNotFound, "vendor %d does not exist", in.VendorID)
	}
	if err != nil {
		return nil, err
	}
	if !active {
		return nil, refuse(http.StatusUnprocessableEntity, "vendor %d (%s) is not active", in.VendorID, vendor)
	}
	var lastBuyer, lastShip *int
	_ = tx.QueryRow(ctx, `select employeeid, shipmethodid from purchasing.purchaseorderheader
		where vendorid = $1 order by orderdate desc, purchaseorderid desc limit 1`, in.VendorID).Scan(&lastBuyer, &lastShip)
	buyer := in.BuyerEmployeeID
	if buyer == nil {
		buyer = lastBuyer
	}
	if buyer == nil {
		var id int
		err := tx.QueryRow(ctx, `select businessentityid from humanresources.employee
			where currentflag and jobtitle ilike '%buyer%' order by businessentityid limit 1`).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, refuse(http.StatusUnprocessableEntity, "no buyer is on record; give buyer_employee_id")
		}
		if err != nil {
			return nil, err
		}
		buyer = &id
	} else {
		var ok bool
		if err := tx.QueryRow(ctx, `select exists (select 1 from humanresources.employee where businessentityid = $1)`, *buyer).Scan(&ok); err != nil {
			return nil, err
		}
		if !ok {
			return nil, refuse(http.StatusNotFound, "employee %d does not exist", *buyer)
		}
	}
	ship := in.ShipMethodID
	if ship == nil {
		ship = lastShip
	}
	if ship == nil {
		one := 1
		ship = &one
	}
	var shipOK bool
	if err := tx.QueryRow(ctx, `select exists (select 1 from purchasing.shipmethod where shipmethodid = $1)`, *ship).Scan(&shipOK); err != nil {
		return nil, err
	}
	if !shipOK {
		return nil, refuse(http.StatusNotFound, "ship method %d does not exist", *ship)
	}

	ordered := s.now()
	type line struct {
		LineID      int     `json:"line_id"`
		ProductID   int     `json:"product_id"`
		ProductName string  `json:"product_name"`
		Quantity    int     `json:"quantity"`
		UnitPrice   float64 `json:"unit_price"`
		LineTotal   float64 `json:"line_total"`
		DueDate     string  `json:"due_date"`
		due         time.Time
	}
	lines := make([]line, 0, len(in.Items))
	subtotal := 0.0
	for i, item := range in.Items {
		if err := positive(fmt.Sprintf("items[%d].quantity", i), item.Quantity, math.MaxInt16); err != nil {
			return nil, err
		}
		name, _, err := productName(ctx, tx, item.ProductID)
		if err != nil {
			return nil, err
		}
		var price *float64
		var lead *int
		err = tx.QueryRow(ctx, `select standardprice::float8, averageleadtime from purchasing.productvendor
			where productid = $1 and businessentityid = $2`, item.ProductID, in.VendorID).Scan(&price, &lead)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		if item.UnitPrice != nil {
			if *item.UnitPrice < 0 {
				return nil, refuse(http.StatusBadRequest, "items[%d].unit_price must be zero or more", i)
			}
			price = item.UnitPrice
		}
		if price == nil {
			return nil, refuse(http.StatusUnprocessableEntity, "vendor %d (%s) has no price for product %d (%s); give unit_price", in.VendorID, vendor, item.ProductID, name)
		}
		due, err := day(fmt.Sprintf("items[%d].due_date", i), item.DueDate)
		if err != nil {
			return nil, err
		}
		if due == nil {
			days := 14
			if lead != nil {
				days = *lead
			}
			d := midnight(ordered).AddDate(0, 0, days)
			due = &d
		}
		if due.Before(midnight(ordered)) {
			return nil, refuse(http.StatusUnprocessableEntity, "items[%d].due_date is before the order date", i)
		}
		l := line{ProductID: item.ProductID, ProductName: name, Quantity: item.Quantity, UnitPrice: cents(*price), due: *due, DueDate: dateText(*due)}
		l.LineTotal = cents(float64(l.Quantity) * l.UnitPrice)
		subtotal += l.LineTotal
		lines = append(lines, l)
	}
	subtotal = cents(subtotal)
	tax, freight := cents(subtotal*0.08), cents(subtotal*0.025)

	id, err := nextID(ctx, tx, "purchasing.purchaseorderheader", "purchaseorderid")
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `insert into purchasing.purchaseorderheader
		(purchaseorderid, revisionnumber, status, employeeid, vendorid, shipmethodid, orderdate, shipdate, subtotal, taxamt, freight, modifieddate)
		values ($1, 0, 1, $2, $3, $4, $5, null, $6, $7, $8, $5)`,
		id, *buyer, in.VendorID, *ship, ordered, subtotal, tax, freight); err != nil {
		return nil, err
	}
	nextLine, err := nextID(ctx, tx, "purchasing.purchaseorderdetail", "purchaseorderdetailid")
	if err != nil {
		return nil, err
	}
	for i := range lines {
		lines[i].LineID = nextLine + i
		if _, err := tx.Exec(ctx, `insert into purchasing.purchaseorderdetail
			(purchaseorderid, purchaseorderdetailid, duedate, orderqty, productid, unitprice, receivedqty, rejectedqty, modifieddate)
			values ($1, $2, $3, $4, $5, $6, 0, 0, $7)`,
			id, lines[i].LineID, lines[i].due, lines[i].Quantity, lines[i].ProductID, lines[i].UnitPrice, ordered); err != nil {
			return nil, err
		}
	}
	return map[string]any{
		"purchase_order_id": id, "status": "pending", "vendor_id": in.VendorID, "vendor_name": vendor,
		"buyer_employee_id": *buyer, "order_date": dateText(ordered), "subtotal": subtotal, "tax": tax,
		"freight": freight, "total_due": cents(subtotal + tax + freight), "lines": lines,
		"message": sentence(fmt.Sprintf("purchase order %d placed with %s", id, vendor)),
	}, nil
}

type workOrderIn struct {
	ProductID int     `json:"product_id"`
	Quantity  int     `json:"quantity"`
	StartDate *string `json:"start_date"`
	DueDate   *string `json:"due_date"`
}

func (s *Server) createWorkOrder(ctx context.Context, tx pgx.Tx, raw json.RawMessage) (any, error) {
	var in workOrderIn
	if err := decode(raw, &in); err != nil {
		return nil, err
	}
	if err := positive("quantity", in.Quantity, math.MaxInt32); err != nil {
		return nil, err
	}
	name, made, err := productName(ctx, tx, in.ProductID)
	if err != nil {
		return nil, err
	}
	if !made {
		return nil, refuse(http.StatusUnprocessableEntity, "product %d (%s) is bought, not made; place a purchase order for it", in.ProductID, name)
	}
	start, err := day("start_date", in.StartDate)
	if err != nil {
		return nil, err
	}
	if start == nil {
		d := midnight(s.now())
		start = &d
	}
	due, err := day("due_date", in.DueDate)
	if err != nil {
		return nil, err
	}
	if due == nil {
		d := start.AddDate(0, 0, 7)
		due = &d
	}
	if due.Before(*start) {
		return nil, refuse(http.StatusUnprocessableEntity, "due_date is before start_date")
	}
	id, err := nextID(ctx, tx, "production.workorder", "workorderid")
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `insert into production.workorder
		(workorderid, productid, orderqty, scrappedqty, startdate, enddate, duedate, scrapreasonid, modifieddate)
		values ($1, $2, $3, 0, $4, null, $5, null, $6)`, id, in.ProductID, in.Quantity, *start, *due, s.now()); err != nil {
		return nil, err
	}
	return map[string]any{"work_order_id": id, "product_id": in.ProductID, "product_name": name, "quantity": in.Quantity,
		"start_date": dateText(*start), "due_date": dateText(*due),
		"message": sentence(fmt.Sprintf("work order %d started for %d %s", id, in.Quantity, name))}, nil
}

type transferIn struct {
	ProductID      int     `json:"product_id"`
	FromLocationID int     `json:"from_location_id"`
	ToLocationID   int     `json:"to_location_id"`
	Quantity       int     `json:"quantity"`
	Note           *string `json:"note"`
}

func locationName(ctx context.Context, tx pgx.Tx, id int) (string, error) {
	var name string
	err := tx.QueryRow(ctx, `select name from production.location where locationid = $1`, id).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", refuse(http.StatusNotFound, "location %d does not exist", id)
	}
	return name, err
}

func (s *Server) transferStock(ctx context.Context, tx pgx.Tx, raw json.RawMessage) (any, error) {
	var in transferIn
	if err := decode(raw, &in); err != nil {
		return nil, err
	}
	if err := positive("quantity", in.Quantity, math.MaxInt16); err != nil {
		return nil, err
	}
	if in.FromLocationID == in.ToLocationID {
		return nil, refuse(http.StatusBadRequest, "from_location_id and to_location_id must differ")
	}
	name, _, err := productName(ctx, tx, in.ProductID)
	if err != nil {
		return nil, err
	}
	from, err := locationName(ctx, tx, in.FromLocationID)
	if err != nil {
		return nil, err
	}
	to, err := locationName(ctx, tx, in.ToLocationID)
	if err != nil {
		return nil, err
	}
	var have int
	err = tx.QueryRow(ctx, `select quantity from production.productinventory
		where productid = $1 and locationid = $2 for update`, in.ProductID, in.FromLocationID).Scan(&have)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, refuse(http.StatusConflict, "%s holds no stock of product %d (%s)", from, in.ProductID, name)
	}
	if err != nil {
		return nil, err
	}
	if have < in.Quantity {
		return nil, refuse(http.StatusConflict, "%s holds only %d of product %d (%s)", from, have, in.ProductID, name)
	}
	now := s.now()
	if _, err := tx.Exec(ctx, `update production.productinventory set quantity = quantity - $3, modifieddate = $4
		where productid = $1 and locationid = $2`, in.ProductID, in.FromLocationID, in.Quantity, now); err != nil {
		return nil, err
	}
	var after int
	err = tx.QueryRow(ctx, `update production.productinventory set quantity = quantity + $3, modifieddate = $4
		where productid = $1 and locationid = $2 returning quantity`, in.ProductID, in.ToLocationID, in.Quantity, now).Scan(&after)
	if errors.Is(err, pgx.ErrNoRows) {
		after = in.Quantity
		_, err = tx.Exec(ctx, `insert into production.productinventory (productid, locationid, shelf, bin, quantity, modifieddate)
			values ($1, $2, 'N/A', 0, $3, $4)`, in.ProductID, in.ToLocationID, in.Quantity, now)
	}
	if err != nil {
		return nil, refuse(http.StatusUnprocessableEntity, "%s cannot take %d more of product %d: %v", to, in.Quantity, in.ProductID, err)
	}
	var id int
	if err := tx.QueryRow(ctx, `insert into demo_ops.stock_transfer (product_id, from_location_id, to_location_id, quantity, note, transferred_at)
		values ($1, $2, $3, $4, $5, $6) returning transfer_id`, in.ProductID, in.FromLocationID, in.ToLocationID, in.Quantity, in.Note, now).Scan(&id); err != nil {
		return nil, err
	}
	return map[string]any{"transfer_id": id, "product_id": in.ProductID, "product_name": name, "quantity": in.Quantity,
		"from_location": from, "from_quantity_after": have - in.Quantity, "to_location": to, "to_quantity_after": after,
		"message": sentence(fmt.Sprintf("moved %d %s from %s to %s", in.Quantity, name, from, to))}, nil
}

type customerMessageIn struct {
	SalesOrderID int     `json:"sales_order_id"`
	Subject      string  `json:"subject"`
	Body         string  `json:"body"`
	NewShipDate  *string `json:"new_ship_date"`
}

func text(field, v string, max int) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", refuse(http.StatusBadRequest, "%s is required", field)
	}
	if len([]rune(v)) > max {
		return "", refuse(http.StatusBadRequest, "%s is longer than %d characters", field, max)
	}
	return v, nil
}

func (s *Server) sendCustomerMessage(ctx context.Context, tx pgx.Tx, raw json.RawMessage) (any, error) {
	var in customerMessageIn
	if err := decode(raw, &in); err != nil {
		return nil, err
	}
	subject, err := text("subject", in.Subject, 200)
	if err != nil {
		return nil, err
	}
	body, err := text("body", in.Body, 8000)
	if err != nil {
		return nil, err
	}
	shipDate, err := day("new_ship_date", in.NewShipDate)
	if err != nil {
		return nil, err
	}
	var ordered time.Time
	var email, person, store *string
	err = tx.QueryRow(ctx, `
		select h.orderdate, e.emailaddress, nullif(trim(concat_ws(' ', p.firstname, p.lastname)), ''), st.name
		  from sales.salesorderheader h
		  join sales.customer c on c.customerid = h.customerid
		  left join person.person p on p.businessentityid = c.personid
		  left join person.emailaddress e on e.businessentityid = c.personid
		  left join sales.store st on st.businessentityid = c.storeid
		 where h.salesorderid = $1
		 order by e.emailaddressid
		 limit 1`, in.SalesOrderID).Scan(&ordered, &email, &person, &store)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, refuse(http.StatusNotFound, "sales order %d does not exist", in.SalesOrderID)
	}
	if err != nil {
		return nil, err
	}
	if email == nil || strings.TrimSpace(*email) == "" {
		return nil, refuse(http.StatusUnprocessableEntity, "the customer of sales order %d has no email address", in.SalesOrderID)
	}
	name := person
	if store != nil {
		joined := *store
		if person != nil {
			joined = *person + ", " + *store
		}
		name = &joined
	}
	if shipDate != nil {
		if shipDate.Before(midnight(ordered)) {
			return nil, refuse(http.StatusUnprocessableEntity, "new_ship_date is before the order date %s", dateText(ordered))
		}
		if _, err := tx.Exec(ctx, `update sales.salesorderheader set duedate = $2, modifieddate = $3 where salesorderid = $1`,
			in.SalesOrderID, *shipDate, s.now()); err != nil {
			return nil, err
		}
	}
	var id int
	var sent time.Time
	if err := tx.QueryRow(ctx, `insert into demo_ops.sent_message (kind, recipient, recipient_name, subject, body, sales_order_id, new_ship_date, sent_at)
		values ('customer_email', $1, $2, $3, $4, $5, $6, $7) returning message_id, sent_at`,
		*email, name, subject, body, in.SalesOrderID, shipDate, s.now()).Scan(&id, &sent); err != nil {
		return nil, err
	}
	out := map[string]any{"message_id": id, "status": "sent to the demo outbox", "kind": "customer_email", "recipient": *email,
		"message": "Message sent to " + *email + ".",
		"subject": subject, "sales_order_id": in.SalesOrderID, "sent_at": sent.UTC().Format(time.RFC3339)}
	if name != nil {
		out["recipient_name"] = *name
	}
	if shipDate != nil {
		out["new_ship_date"] = dateText(*shipDate)
	}
	return out, nil
}

type teamAlertIn struct {
	Channel string `json:"channel"`
	Message string `json:"message"`
}

func (s *Server) sendTeamAlert(ctx context.Context, tx pgx.Tx, raw json.RawMessage) (any, error) {
	var in teamAlertIn
	if err := decode(raw, &in); err != nil {
		return nil, err
	}
	channel, err := text("channel", in.Channel, 80)
	if err != nil {
		return nil, err
	}
	message, err := text("message", in.Message, 4000)
	if err != nil {
		return nil, err
	}
	var id int
	var sent time.Time
	if err := tx.QueryRow(ctx, `insert into demo_ops.sent_message (kind, recipient, body, sent_at)
		values ('team_alert', $1, $2, $3) returning message_id, sent_at`, channel, message, s.now()).Scan(&id, &sent); err != nil {
		return nil, err
	}
	return map[string]any{"message_id": id, "status": "posted to the demo outbox", "kind": "team_alert", "recipient": channel,
		"message": "Alert posted to " + channel + ".",
		"sent_at": sent.UTC().Format(time.RFC3339)}, nil
}
