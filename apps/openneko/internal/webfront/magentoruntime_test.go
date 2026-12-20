package webfront

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/open-neko/neko/apps/openneko/internal/packs"
	"github.com/open-neko/neko/apps/openneko/internal/secrets"
)

func magentoPackAction(t *testing.T, kind string) map[string]any {
	t.Helper()
	bundle, err := packs.LoadBundle(filepath.Join("..", "..", "..", "..", "packs", "magento"))
	if err != nil {
		t.Fatal(err)
	}
	for _, art := range bundle.Artifacts {
		if art.Kind == packs.KindAction && art.Record()["kind"] == kind {
			return art.Record()
		}
	}
	t.Fatalf("the Magento pack declares no action %s", kind)
	return nil
}

func magentoPackOperation(t *testing.T, operationID string) *changesetOperation {
	t.Helper()
	bundle, err := packs.LoadBundle(filepath.Join("..", "..", "..", "..", "packs", "magento"))
	if err != nil {
		t.Fatal(err)
	}
	for _, art := range bundle.Artifacts {
		if art.Kind != packs.KindAction {
			continue
		}
		raw, _ := json.Marshal(art.Record())
		def, ok := parseChangesetDefinition(raw)
		if !ok {
			continue
		}
		for _, op := range def.Adapter.Operations {
			if op.OperationID == operationID {
				return &op
			}
		}
	}
	return nil
}

func TestMagentoRuntimeParityFixture(t *testing.T) {
	raw, err := os.ReadFile("../packs/testdata/magento_runtime_parity.json")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := jsParse(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range jsGet(parsed, "reconciliation").([]any) {
		var op changesetOperation
		if err := json.Unmarshal([]byte(jsStringify(jsGet(item, "operation"), false)), &op); err != nil {
			t.Fatal(err)
		}
		if declared := magentoPackOperation(t, op.OperationID); declared != nil {
			if declared.ReadPath != op.ReadPath || declared.EntityType != op.EntityType {
				t.Fatalf("reconciliation %q: the pack declares %s %s", jsGet(item, "name"), declared.ReadPath, declared.EntityType)
			}
			op = *declared
		}
		got := changesetConfirmed(&op, asJSObj(jsGet(item, "reconciled")), jsGet(item, "expected"))
		if got != jsGet(item, "confirmed") {
			t.Errorf("reconciliation %q: got %v", jsGet(item, "name"), got)
		}
	}
	for _, item := range jsGet(parsed, "mutationField").([]any) {
		field, err := changesetMutationField("magento_operator_v2_", jsGet(item, "root").(string))
		if want, ok := jsGet(item, "error").(string); ok {
			if err == nil || err.Error() != want {
				t.Errorf("mutation field %v: got %q, %v", jsGet(item, "root"), field, err)
			}
		} else if err != nil || field != jsGet(item, "field") {
			t.Errorf("mutation field %v: got %q, %v", jsGet(item, "root"), field, err)
		}
	}
	bulk := magentoPackOperation(t, "magentoBulkUpdateProducts").Async
	for _, item := range jsGet(parsed, "terminalBulk").([]any) {
		if got := bulk.terminal(jsGet(item, "status").(float64)); got != jsGet(item, "terminal") {
			t.Errorf("bulk status %v: got %v", jsGet(item, "status"), got)
		}
	}
}

func TestMagentoReadBoundaries(t *testing.T) {
	ctx := context.Background()
	var mu sync.Mutex
	var lastURL string
	reply := `{"items":[{"sku":"sku-a","source_code":"warehouse","quantity":21,"status":1}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		lastURL = r.URL.String()
		body := reply
		mu.Unlock()
		if body == "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	rt := &changesetRuntime{packName: "Magento", baseURL: srv.URL, readPrefix: "/rest/default", pathDefaults: jsObjOf("storeCode", "default"), token: "t"}
	inventory := magentoPackOperation(t, "magentoSaveSourceItems")
	body, _ := jsParse([]byte(`{"sourceItems":[{"sku":"sku-a","source_code":"warehouse","quantity":21,"status":1}]}`))
	legacy := jsObjOf("searchCriteria[filter_groups][0][filters][0][value]", "wrong-sku")
	if _, err := readChangesetEntity(ctx, rt, inventory, emptyJSObj(), legacy, body); err == nil || !strings.Contains(err.Error(), "does not reach the local or private address") {
		t.Fatalf("a fixed local address: %v", err)
	}
	rt.privateHosts = true

	got, err := readChangesetEntity(ctx, rt, inventory, emptyJSObj(), legacy, body)
	if err != nil || jsGet(got, "quantity") != float64(21) {
		t.Fatalf("source item read: %v %v", jsStringify(got, false), err)
	}
	if strings.Contains(lastURL, "wrong-sku") || !strings.Contains(lastURL, "%5Bvalue%5D=sku-a") || !strings.Contains(lastURL, "%5Bvalue%5D=warehouse") {
		t.Fatalf("source item filters: %s", lastURL)
	}
	for _, bad := range []string{
		`{"items":[{"sku":"sku-a","source_code":"warehouse"},{"sku":"sku-a","source_code":"warehouse"}]}`,
		`{"items":[{"sku":"sku-a","source_code":"default"}]}`,
		`{}`,
	} {
		mu.Lock()
		reply = bad
		mu.Unlock()
		if _, err := readChangesetEntity(ctx, rt, inventory, emptyJSObj(), emptyJSObj(), body); err == nil || !strings.Contains(err.Error(), "Magento source-item read") {
			t.Fatalf("source item reply %s: %v", bad, err)
		}
	}
	mu.Lock()
	reply = `{"items":[]}`
	mu.Unlock()
	if got, err := readChangesetEntity(ctx, rt, inventory, emptyJSObj(), emptyJSObj(), body); got != nil || err != nil {
		t.Fatalf("empty source item collection: %v %v", got, err)
	}
	two, _ := jsParse([]byte(`{"sourceItems":[{"sku":"a","source_code":"w"},{"sku":"b","source_code":"w"}]}`))
	if _, err := readChangesetEntity(ctx, rt, inventory, emptyJSObj(), emptyJSObj(), two); err == nil || !strings.Contains(err.Error(), "exactly one source item") {
		t.Fatalf("two source items: %v", err)
	}

	order := magentoPackOperation(t, "magentoUpdateOrder")
	for _, entity := range []string{`{}`, `{"entity_id":64}`, `{"entity_id":0}`, `{"entity_id":"63"}`} {
		b, _ := jsParse([]byte(`{"entity":` + entity + `}`))
		if _, err := readChangesetEntity(ctx, rt, order, jsObjOf("id", float64(63)), emptyJSObj(), b); err == nil || !strings.Contains(err.Error(), "entity.entity_id to match") {
			t.Fatalf("order identity %s: %v", entity, err)
		}
	}
	mu.Lock()
	reply = ""
	mu.Unlock()
	b, _ := jsParse([]byte(`{"entity":{"entity_id":63}}`))
	if _, err := readChangesetEntity(ctx, rt, order, jsObjOf("id", "63"), emptyJSObj(), b); err == nil || err.Error() != "Magento order update requires an existing order" {
		t.Fatalf("absent order: %v", err)
	}
	if _, err := readChangesetEntity(ctx, rt, &changesetOperation{OperationID: "x", ReadPath: "/V1/products/{sku}"}, jsObjOf("sku", " "), emptyJSObj(), nil); err == nil || err.Error() != "Magento read path is missing sku" {
		t.Fatalf("missing path value: %v", err)
	}
	move := magentoPackOperation(t, "magentoMoveCategory")
	mu.Lock()
	reply = `{"id":5,"position":3}`
	mu.Unlock()
	derived, err := deriveChangesetExpected(ctx, rt, move, jsObjOf("categoryId", float64(9)), jsObjOf("parentId", float64(2), "afterId", float64(5)))
	if err != nil || jsStringify(derived, false) != `{"parentId":2,"afterId":5,"position":4}` || !strings.HasSuffix(lastURL, "/rest/default/V1/categories/5") {
		t.Fatalf("position after a sibling: %s %s %v", jsStringify(derived, false), lastURL, err)
	}
	derived, err = deriveChangesetExpected(ctx, rt, move, jsObjOf("categoryId", float64(9)), jsObjOf("parentId", float64(2)))
	if err != nil || jsStringify(derived, false) != `{"parentId":2,"position":1}` {
		t.Fatalf("first position: %s %v", jsStringify(derived, false), err)
	}
	if _, _, err := changesetGet(ctx, rt, "http://other.example/rest/default/V1/products/a", time.Second); err == nil ||
		err.Error() != "Magento reads only from the address of its API source" {
		t.Fatalf("a read left the source: %v", err)
	}
	metadata := *rt
	metadata.baseURL = "http://169.254.169.254"
	product := magentoPackOperation(t, "magentoUpdateProduct")
	if _, err := readChangesetEntity(ctx, &metadata, product, jsObjOf("sku", "a"), emptyJSObj(), nil); err == nil || !strings.Contains(err.Error(), "link-local") {
		t.Fatalf("a read reached a link-local address: %v", err)
	}
	path, err := changesetNormalizePath(rt, order, jsObjOf("id", "63"))
	if err != nil || jsStringify(path, false) != `{"storeCode":"default","id":63}` {
		t.Fatalf("normalized path: %s %v", jsStringify(path, false), err)
	}
	if _, err := changesetNormalizePath(rt, order, jsObjOf("id", "0")); err == nil {
		t.Fatal("a zero order id passed")
	}
}

func TestChangesetAdapterKinds(t *testing.T) {
	t.Setenv("OPENNEKO_PACKS_DIR", filepath.Join("..", "..", "..", "..", "packs"))
	for raw, want := range map[string]string{
		`{"kind":"a.b","domain":"d","adapter":{"kind":"changeset","operations":{"x":{}}}}`:         adapterChangeset,
		`{"kind":"a.b","domain":"d","adapter":{"kind":"changeset_undo"}}`:                          adapterChangesetUndo,
		`{"kind":"a.b","domain":"d","adapter":{"kind":"handoff"}}`:                                 adapterHandoff,
		`{"kind":"a.b","domain":"d","adapter":{"kind":"magento_changeset","operations":{"x":{}}}}`: adapterChangeset,
		`{"kind":"a.b","domain":"d","adapter":{"kind":"magento_changeset","operations":{}}}`:       adapterChangesetUndo,
		`{"kind":"a.b","domain":"d","adapter":{"kind":"magento_financial_handoff"}}`:               adapterHandoff,
		`{"kind":"a.b","domain":"d","adapter":{"kind":"graphjin_api_operation"}}`:                  "",
	} {
		def, ok := parseChangesetDefinition([]byte(raw))
		if got := ""; ok {
			got = def.role()
			if got != want {
				t.Errorf("%s: %s, want %s", raw, got, want)
			}
		} else if want != "" {
			t.Errorf("%s: not read, want %s", raw, want)
		}
	}
}

type fakeMagento struct {
	mu       sync.Mutex
	products map[string]map[string]any
	calls    []map[string]any
	roles    []string
	bulk     string
	readAuth []string
	receipts []string
	merge    func(stored, sent any) any
	onGet    func()
}

func (m *fakeMagento) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		m.mu.Lock()
		hook := m.onGet
		m.onGet = nil
		m.mu.Unlock()
		if hook != nil {
			hook()
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodPost && r.URL.Path == "/api/v1/graphql" {
		raw, _ := io.ReadAll(r.Body)
		var req struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		_ = json.Unmarshal(raw, &req)
		if strings.Contains(req.Query, "MagentoIndexerReceipt") {
			token := strings.Split(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), ".")
			var claims struct{ Role string }
			if len(token) == 3 {
				payload, _ := base64.RawURLEncoding.DecodeString(token[1])
				_ = json.Unmarshal(payload, &claims)
			}
			m.receipts = append(m.receipts, claims.Role)
			_, _ = w.Write([]byte(`{"data":{"indexer_state":[{"indexer_id":"catalog_product_price","status":"valid","updated":"2026-11-14"}]}}`))
			return
		}
		call, _ := req.Variables["call"].(map[string]any)
		m.calls = append(m.calls, call)
		m.roles = append(m.roles, r.Header.Get("X-Role"))
		apply := func(sku string, product map[string]any) {
			current := m.products[sku]
			for k, v := range product {
				if k == "custom_attributes" {
					if m.merge != nil {
						current[k] = m.merge(current[k], v)
						continue
					}
					current[k] = mergeStoreAttributes(current[k], v)
					continue
				}
				current[k] = v
			}
		}
		field := "magento_update_product"
		response := `"{\"sku\":\"SKU-1\"}"`
		if strings.Contains(req.Query, "magento_bulk_update_products") {
			field = "magento_bulk_update_products"
			for _, item := range call["body"].([]any) {
				product := item.(map[string]any)["product"].(map[string]any)
				apply(product["sku"].(string), product)
			}
			response = `"{\"bulk_uuid\":\"bulk-0001-uuid\"}"`
		} else {
			body, _ := call["body"].(map[string]any)
			product, _ := body["product"].(map[string]any)
			apply(call["path"].(map[string]any)["sku"].(string), product)
		}
		_, _ = w.Write([]byte(`{"data":{"` + field + `":{"ok":true,"status_code":200,"operation_id":"op","request_id":"req-1","response_json":` + response + `}}}`))
		return
	}
	m.readAuth = append(m.readAuth, r.Header.Get("Authorization"))
	if strings.HasPrefix(r.URL.Path, "/rest/default/V1/bulk/") {
		_, _ = w.Write([]byte(m.bulk))
		return
	}
	if sku, ok := strings.CutPrefix(r.URL.Path, "/rest/default/V1/products/"); ok {
		product, found := m.products[sku]
		if !found {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		raw, _ := json.Marshal(product)
		_, _ = w.Write(raw)
		return
	}
	w.WriteHeader(http.StatusNotFound)
}

func mergeStoreAttributes(stored, sent any) any {
	out, _ := stored.([]any)
	for _, s := range sent.([]any) {
		item := s.(map[string]any)
		out = slices.DeleteFunc(out, func(o any) bool { return o.(map[string]any)["attribute_code"] == item["attribute_code"] })
		if item["value"] != "" && item["value"] != nil {
			out = append(out, item)
		}
	}
	return out
}

func TestMagentoChangesetRuntime(t *testing.T) {
	packsDir, err := filepath.Abs(filepath.Join("..", "..", "..", "..", "packs"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENNEKO_PACKS_DIR", packsDir)
	f, db := memoryFront(t)
	a := f.API
	ctx := context.Background()
	seedRiver(t, db, f)
	saved := changesetAsyncPoll
	changesetAsyncPoll = 10 * time.Millisecond
	defer func() { changesetAsyncPoll = saved }()

	shop := &fakeMagento{
		products: map[string]map[string]any{
			"SKU-1": {"sku": "SKU-1", "name": "Old", "price": 10.0},
			"SKU-2": {"sku": "SKU-2", "name": "Two", "price": 20.0},
		},
		bulk: `{"operations_list":[{"id":1,"status":1}]}`,
	}
	srv := httptest.NewServer(shop)
	defer srv.Close()
	graphqlURL := srv.URL + "/api/v1/graphql"
	const sourceID = "52222222-2222-4222-8222-222222222222"
	seed(t, db, `insert into data_source (id, org_id, kind, name, graphql_url, mcp_url, auth_mode, is_default, enabled)
		values ($1, 'org', 'graphjin', 'magento', $2, $3, 'jwt', true, true)`, sourceID, graphqlURL, srv.URL+"/api/v1/mcp")
	cfg, _ := json.Marshal(map[string]any{
		"magento.base_url":      srv.URL + "/",
		"magento.store_code":    "default",
		"magento.base_currency": "EUR",
		"_runtime":              map[string]any{"source": map[string]any{"id": sourceID, "graphqlUrl": graphqlURL, "authMode": "jwt"}},
	})
	const installID = "51111111-1111-4111-8111-111111111111"
	seed(t, db, `insert into pack_install (id, org_id, pack_id, version, status, manifest_hash, config, installed_at)
		values ($2, 'org', 'magento', '2.0.0', 'installed', 'h', $1::jsonb, now())`, string(cfg), installID)
	if err := secrets.Write(secrets.Store{"pack.magento": {"MAGENTO_INTEGRATION_TOKEN": "magento-secret-token"}}, a.SecretsDir); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"magento.manage_catalog", "magento.undo_changeset", "magento.financial_handoff"} {
		def, _ := json.Marshal(magentoPackAction(t, kind))
		seed(t, db, `insert into pack_action_definition (org_id, kind, description, definition, definition_hash, readiness, enabled)
			values ('org', $1, $1, $2::jsonb, 'h', 'ready', true)`, kind, string(def))
		seed(t, db, `insert into pack_artifact (pack_install_id, org_id, artifact_kind, artifact_key, target_ref, desired_hash, last_applied_hash, ownership, readiness)
			values ($1, 'org', 'action', $2, $2, 'h', 'h', 'managed', 'ready')`, installID, kind)
	}
	seed(t, db, `insert into pack_domain_control (org_id, pack_id, domain, risk_class, enabled, auto_execute, caps) values ('org', 'magento', 'catalog', 2, true, true, '{}')`)

	create := func(kind, status, payload string) (string, string, error) {
		in, _ := jsParse([]byte(`{"orgId":"org","scope":"external","kind":"` + kind + `","status":"` + status +
			`","summary":"Rename product","actorUserId":"member","actorRole":"member","actorBackend":"ax","payload":` + payload + `}`))
		out, err := a.createActionRequestInGo(ctx, in.(*jsObj))
		if err != nil {
			return "", "", err
		}
		return out.vals["id"].(string), out.vals["status"].(string), nil
	}
	approve := func(id string) {
		seed(t, db, `update action_request set status = 'approved', approved_by_user_id = 'admin', approved_at = now() where id = $1::uuid`, id)
	}
	text := func(q string, args ...any) string { t.Helper(); return rowText(t, db, q, args...) }

	reqID, status, err := create("magento.manage_catalog", "pending_approval",
		`{"operation":"product_update","scope":{"store":"default"},"idempotency_key":"rename-sku-1","rows":[{"entity_ref":"SKU-1","path":{"sku":"SKU-1"},"body":{"product":{"name":"New"}}}]}`)
	if err != nil || status != "pending_approval" {
		t.Fatalf("create change: %s %v", status, err)
	}
	changeset := text(`select payload->>'changeset_id' from action_request where id = $1::uuid`, reqID)
	if got := text(`select payload->'preview'->>'execution_mode' || '|' || (payload->'preview'->'rows'->0->'before')::text from action_request where id = $1::uuid`, reqID); got !=
		`controlled_automation_eligible|{"name": "Old"}` {
		t.Fatalf("preview: %s", got)
	}
	if got := text(`select payload->'preview'->'units'->'price'->>'unit' || '|' || (payload->'preview'->'units'->'price'->>'currency') from action_request where id = $1::uuid`, reqID); got != "money|EUR" {
		t.Fatalf("preview units: %s", got)
	}
	if got := text(`select c.status || '|' || c.risk_class || '|' || r.status || '|' || (r.before_image->>'name') from action_changeset c join action_changeset_row r on r.changeset_id = c.id where c.id = $1::uuid`, changeset); got != "pending_approval|2|draft|Old" {
		t.Fatalf("stored change-set: %s", got)
	}
	if got := text(`select string_agg(event, ',' order by seq) from audit_chain where org_id = 'org' and entity_kind = 'action_changeset'`); got != "previewed" {
		t.Fatalf("preview audit: %s", got)
	}

	approve(reqID)
	if err := a.ActionExecute(ctx, "org", reqID); err != nil {
		t.Fatal(err)
	}
	if got := text(`select r.status || '|' || e.status || '|' || e.changeset_id::text || '|' || e.command_or_operation || '|' || (e.result->>'applied') || '|' || (e.result->'indexers'->0->>'indexer_id')
		from action_request r join action_execution e on e.action_request_id = r.id where r.id = $1::uuid`, reqID); got != "executed|succeeded|"+changeset+"|product_update|1|catalog_product_price" {
		t.Fatalf("execution: %s", got)
	}
	if got := text(`select c.status || '|' || c.approved_by_user_id || '|' || r.status || '|' || r.external_ref || '|' || (r.reconciled_image->>'name') from action_changeset c join action_changeset_row r on r.changeset_id = c.id where c.id = $1::uuid`, changeset); got != "applied|admin|applied|req-1|New" {
		t.Fatalf("applied change-set: %s", got)
	}
	if _, _, activity, err := a.packActivity(ctx, "org", "magento", nil); err != nil || jsStringOrEmpty(jsGet(activity.([]any)[0], "description")) != "The name of SKU-1 is now New." {
		t.Fatalf("activity: %v %s", err, jsStringify(activity, false))
	}
	shop.mu.Lock()
	call, _ := json.Marshal(shop.calls[0])
	role := shop.roles[0]
	receipts := slices.Clone(shop.receipts)
	shop.mu.Unlock()
	if string(call) != `{"body":{"product":{"name":"New"}},"path":{"sku":"SKU-1","storeCode":"default"}}` || role != "magento_ops_executor" {
		t.Fatalf("mutation call: %s %s", call, role)
	}
	if !slices.Equal(receipts, []string{"member"}) {
		t.Fatalf("receipt roles: %v", receipts)
	}

	if got := text(`select coalesce(pack_id, '') from action_changeset where id = $1::uuid`, changeset); got != "magento" {
		t.Fatalf("change set pack: %q", got)
	}
	seed(t, db, `update action_changeset set pack_id = 'ledger' where id = $1::uuid`, changeset)
	if _, _, err := create("magento.undo_changeset", "pending_approval", `{"changeset_id":"`+changeset+`","idempotency_key":"undo-other-pack"}`); err == nil ||
		err.Error() != "This change was not made by Magento, so Magento cannot undo it." {
		t.Fatalf("undo of another pack's change: %v", err)
	}
	seed(t, db, `update action_changeset set pack_id = 'magento' where id = $1::uuid`, changeset)
	if got := text(`select e.result->>'message' from action_execution e where e.action_request_id = $1::uuid`, reqID); got != "The name of SKU-1 is now New. To undo this change, ask in chat." {
		t.Fatalf("done message: %s", got)
	}
	latestID, _, err := create("magento.undo_changeset", "pending_approval", `{"entity_ref":"sku-1"}`)
	if err != nil {
		t.Fatalf("undo of the latest change of a record: %v", err)
	}
	if got := text(`select c.inverse_of_id::text from action_request r join action_changeset c on c.id = (r.payload->>'changeset_id')::uuid where r.id = $1::uuid`, latestID); got != changeset {
		t.Fatalf("the undo found %s, want %s", got, changeset)
	}
	var latest actionRequestOut
	if latest, err = scanActionRequest(db.QueryRow(ctx, `select `+actionRequestColumns+` from action_request where id = $1::uuid`, latestID)); err != nil {
		t.Fatal(err)
	}
	latestPayload, _ := jsParse(latest.Payload)
	if facts := buildApprovalFacts(latest.Kind, latestPayload, approvalEnv{}); facts.Headline != "Undo a product name change" || len(facts.Lines) != 1 ||
		facts.Lines[0] != "Restore the name of SKU-1 to Old." {
		t.Fatalf("undo card: %+v", facts)
	}
	if _, _, err := create("magento.undo_changeset", "pending_approval", `{"entity_ref":"SKU-9"}`); err == nil ||
		err.Error() != "OpenNeko finds no applied Magento change of SKU-9 that it can undo." {
		t.Fatalf("undo of a record with no change: %v", err)
	}
	if _, _, err := create("magento.undo_changeset", "pending_approval", `{"changeset_id":"`+changeset+`","idempotency_key":"undo-twice-sku-1"}`); err == nil ||
		!strings.HasPrefix(err.Error(), "An undo of this Magento change already waits for a decision.") {
		t.Fatalf("a second undo of a change with a waiting undo: %v", err)
	}
	seed(t, db, `update action_changeset set status = 'cancelled' where inverse_of_id = $1::uuid`, changeset)
	undoID, _, err := create("magento.undo_changeset", "pending_approval", `{"changeset_id":"`+changeset+`","idempotency_key":"undo-rename-sku-1"}`)
	if err != nil {
		t.Fatalf("create undo: %v", err)
	}
	inverse := text(`select payload->>'changeset_id' from action_request where id = $1::uuid`, undoID)
	if got := text(`select c.inverse_of_id::text || '|' || c.summary || '|' || r.after_image::text from action_changeset c join action_changeset_row r on r.changeset_id = c.id where c.id = $1::uuid`, inverse); got !=
		changeset+`|Undo: Rename product|{"product": {"name": "Old"}}` {
		t.Fatalf("inverse draft: %s", got)
	}
	shop.mu.Lock()
	shop.products["SKU-1"]["name"] = "Edited in Magento"
	shop.mu.Unlock()
	approve(undoID)
	if err := a.ActionExecute(ctx, "org", undoID); err != nil {
		t.Fatal(err)
	}
	if got := text(`select r.status || '|' || e.status || '|' || c.status || '|' || cr.status from action_request r
		join action_execution e on e.action_request_id = r.id
		join action_changeset c on c.id = (r.payload->>'changeset_id')::uuid
		join action_changeset_row cr on cr.changeset_id = c.id where r.id = $1::uuid`, undoID); got != "executed|reconcile_required|reconcile_required|drifted" {
		t.Fatalf("drifted undo: %s", got)
	}
	shop.mu.Lock()
	writes := len(shop.calls)
	shop.mu.Unlock()
	if writes != 1 {
		t.Fatalf("a drifted row reached Magento: %d writes", writes)
	}

	if _, _, err := create("magento.manage_catalog", "approved",
		`{"operation":"product_update","scope":{"store":"default"},"idempotency_key":"cost-sku-1","rows":[{"entity_ref":"SKU-1","path":{"sku":"SKU-1"},"body":{"product":{"custom_attributes":[{"attribute_code":"cost","value":"4"}]}}}]}`); err == nil ||
		err.Error() != "This Magento change requires approval from a human administrator" {
		t.Fatalf("cost change without a person: %v", err)
	}

	seed(t, db, `insert into pack_auto_rule (id, org_id, pack_id, name, instruction, domain, action_kind, daily_cap, cooldown_seconds, enabled)
		values ('62222222-2222-4222-8222-222222222222', 'org', 'magento', 'rename', 'rename', 'catalog', 'magento.manage_catalog', 1, 3600, true)`)
	seed(t, db, `with c as (insert into action_changeset (org_id, domain, operation_id, risk_class, idempotency_key, status, cap_snapshot, pack_id)
		values ('org', 'catalog', 'item_update', 2, 'ledger-sku-2', 'applied', '{"autoExecution":true}', 'ledger') returning id)
		insert into action_changeset_row (changeset_id, row_index, entity_ref, operation_id, status, finished_at) select id, 0, 'SKU-2', 'item_update', 'applied', now() from c`)
	autoID, autoStatus, err := create("magento.manage_catalog", "pending_approval",
		`{"operation":"product_update","scope":{"store":"default"},"idempotency_key":"auto-sku-2","auto_rule_id":"62222222-2222-4222-8222-222222222222","rows":[{"entity_ref":"SKU-2","path":{"sku":"SKU-2"},"body":{"product":{"name":"Two B"}}}]}`)
	if err != nil || autoStatus != "approved" {
		t.Fatalf("automatic change: %s %v", autoStatus, err)
	}
	if err := a.ActionExecute(ctx, "org", autoID); err != nil {
		t.Fatal(err)
	}
	if got := text(`select e.status || '|' || c.status || '|' || cr.external_ref || '|' || cr.status || '|' || (c.cap_snapshot->>'autoRuleId') from action_request r
		join action_execution e on e.action_request_id = r.id
		join action_changeset c on c.id = (r.payload->>'changeset_id')::uuid
		join action_changeset_row cr on cr.changeset_id = c.id where r.id = $1::uuid`, autoID); got != "succeeded|applied|req-1|applied|62222222-2222-4222-8222-222222222222" {
		t.Fatalf("automatic change: %s", got)
	}
	if got := text(`select (last_fired_at is not null)::text from pack_auto_rule where pack_id = 'magento' and name = 'rename'`); got != "true" {
		t.Fatalf("rule last fired: %s", got)
	}
	if _, _, err := create("magento.manage_catalog", "pending_approval",
		`{"operation":"product_update","scope":{"store":"default"},"idempotency_key":"auto-sku-2b","auto_rule_id":"62222222-2222-4222-8222-222222222222","rows":[{"entity_ref":"SKU-2","path":{"sku":"SKU-2"},"body":{"product":{"name":"Two C"}}}]}`); err == nil ||
		err.Error() != "Magento automatic rule daily cap of 1 is exhausted" {
		t.Fatalf("daily cap: %v", err)
	}
	if got := text(`select enabled::text || '|' || suspended_reason from pack_auto_rule where pack_id = 'magento' and name = 'rename'`); got != "false|daily_cap_exhausted" {
		t.Fatalf("rule suspended: %s", got)
	}

	bulkID, bulkStatus, err := create("magento.manage_catalog", "pending_approval",
		`{"operation":"product_bulk_update","scope":{"store":"default"},"idempotency_key":"bulk-sku-2","rows":[{"entity_ref":"SKU-2","path":{"sku":"SKU-2"},"body":{"product":{"sku":"SKU-2","name":"Two D"}}}]}`)
	if err != nil || bulkStatus != "pending_approval" {
		t.Fatalf("bulk change: %s %v", bulkStatus, err)
	}
	approve(bulkID)
	if err := a.ActionExecute(ctx, "org", bulkID); err != nil {
		t.Fatal(err)
	}
	if got := text(`select e.status || '|' || c.status || '|' || c.risk_class || '|' || c.bulk_uuid || '|' || cr.status || '|' || (e.result->>'bulk_status_recorded') from action_request r
		join action_execution e on e.action_request_id = r.id
		join action_changeset c on c.id = (r.payload->>'changeset_id')::uuid
		join action_changeset_row cr on cr.changeset_id = c.id where r.id = $1::uuid`, bulkID); got != "succeeded|applied|2|bulk-0001-uuid|applied|true" {
		t.Fatalf("bulk execution: %s", got)
	}
	shop.mu.Lock()
	bulkCall, _ := json.Marshal(shop.calls[len(shop.calls)-1])
	bulkRole := shop.roles[len(shop.roles)-1]
	shop.mu.Unlock()
	if string(bulkCall) != `{"body":[{"product":{"name":"Two D","sku":"SKU-2"}}],"path":{"storeCode":"default"}}` || bulkRole != "magento_ops_executor" {
		t.Fatalf("bulk call: %s %s", bulkCall, bulkRole)
	}

	if _, _, err := create("magento.undo_changeset", "pending_approval", `{}`); err == nil ||
		!strings.HasPrefix(err.Error(), "Several Magento changes can be undone. Ask which one to undo, then give its record in entity_ref: The name of SKU-2 is now Two D (changed "+time.Now().UTC().Format("Jan 2, 2006 at ")) ||
		!strings.Contains(err.Error(), "The name of SKU-1 is now New (changed ") || !strings.Contains(err.Error(), " UTC).") {
		t.Fatalf("undo with no record: %v", err)
	}
	if _, _, err := create("magento.undo_changeset", "pending_approval", `{"changeset_id":"SKU-2"}`); err != nil {
		t.Fatalf("undo with a record in place of the change: %v", err)
	}
	handoffID, _, err := create("magento.financial_handoff", "pending_approval",
		`{"handoff_kind":"online_refund","entity_ref":"order:63","draft":{"amount":12.5},"evidence":{"reason":"damaged"}}`)
	if err != nil {
		t.Fatal(err)
	}
	approve(handoffID)
	if err := a.ActionExecute(ctx, "org", handoffID); err != nil {
		t.Fatal(err)
	}
	if got := text(`select h.status || '|' || h.kind || '|' || e.command_or_operation || '|' || (e.result->>'execute_path') || '|' || r.status from pack_handoff h
		join action_execution e on e.external_ref = h.id::text join action_request r on r.id = h.action_request_id where r.id = $1::uuid and h.pack_id = 'magento'`, handoffID); got != "ready_for_human|online_refund|magento_admin_handoff|false|executed" {
		t.Fatalf("handoff: %s", got)
	}
	if got := text(`select count(*)::text from audit_chain where org_id = 'org' and entity_kind = 'pack_handoff' and event = 'ready_for_human'`); got != "1" {
		t.Fatalf("handoff audit: %s", got)
	}
	refusedID, _, err := create("magento.financial_handoff", "pending_approval",
		`{"handoff_kind":"price_change","entity_ref":"order:63","draft":{"amount":12.5},"evidence":{"reason":"damaged"}}`)
	if err == nil {
		approve(refusedID)
		_ = a.ActionExecute(ctx, "org", refusedID)
	}
	if got := text(`select count(*)::text from pack_handoff where kind = 'price_change'`); got != "0" {
		t.Fatalf("an undeclared handoff kind was stored")
	}

	seed(t, db, `create function refuse_applied_row() returns trigger language plpgsql as $$
		begin if new.status = 'applied' then raise exception 'row store down'; end if; return new; end $$`)
	seed(t, db, `create trigger refuse_applied_row before update on action_changeset_row for each row execute function refuse_applied_row()`)
	lostID, _, err := create("magento.manage_catalog", "pending_approval",
		`{"operation":"product_update","scope":{"store":"default"},"idempotency_key":"lost-row-sku-2","rows":[{"entity_ref":"SKU-2","path":{"sku":"SKU-2"},"body":{"product":{"name":"Two E"}}}]}`)
	if err != nil {
		t.Fatal(err)
	}
	approve(lostID)
	_ = a.ActionExecute(ctx, "org", lostID)
	if got := text(`select c.status || '|' || cr.status from action_request r
		join action_changeset c on c.id = (r.payload->>'changeset_id')::uuid
		join action_changeset_row cr on cr.changeset_id = c.id where r.id = $1::uuid`, lostID); got != "reconcile_required|reconcile_required" {
		t.Fatalf("a row whose status write failed: %s", got)
	}
	seed(t, db, `drop trigger refuse_applied_row on action_changeset_row`)

	seed(t, db, `update action_request set status = 'rejected' where id = $1::uuid`, bulkID)
	stale := &actionRequestRecord{ID: bulkID, OrgID: "org", Kind: "magento.manage_catalog", Status: "pending_approval"}
	if err := a.autoApprovePreparedActionRequest(ctx, stale, "test"); err == nil {
		t.Fatal("automatic approval overwrote a rejected request")
	}
	if got := text(`select status from action_request where id = $1::uuid`, bulkID); got != "rejected" {
		t.Fatalf("rejected request became %s", got)
	}

	bare := t.TempDir()
	if err := os.CopyFS(filepath.Join(bare, "magento"), os.DirFS(filepath.Join(packsDir, "magento"))); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(bare, "magento", "pack.yaml")
	rawManifest, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, []byte(strings.NewReplacer("controls: controls.yaml\n", "", "  page: page.yaml\n", "", "management:\n  label: Manage store operations\n", "").Replace(string(rawManifest))), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENNEKO_PACKS_DIR", bare)
	if _, _, err := create("magento.manage_catalog", "pending_approval",
		`{"operation":"product_update","scope":{"store":"default"},"idempotency_key":"no-controls-sku-2","rows":[{"entity_ref":"SKU-2","path":{"sku":"SKU-2"},"body":{"product":{"name":"Two F"}}}]}`); err == nil ||
		!strings.Contains(err.Error(), "cannot check this change") {
		t.Fatalf("a change ran without the pack controls: %v", err)
	}
	if got := text(`select count(*)::text from action_changeset where idempotency_key = 'no-controls-sku-2'`); got != "0" {
		t.Fatalf("a change-set was stored without the pack controls")
	}
	t.Setenv("OPENNEKO_PACKS_DIR", packsDir)

	shop.mu.Lock()
	reads := slices.Compact(slices.Clone(shop.readAuth))
	shop.mu.Unlock()
	if len(reads) != 1 || reads[0] != "Bearer magento-secret-token" {
		t.Fatalf("reads sent %q, want the declared secret", reads)
	}
	if got := text(`select count(*)::text from audit_chain where org_id = 'org' and payload::text like '%magento-secret-token%'`); got != "0" {
		t.Fatalf("the integration token reached the audit chain")
	}
}

func TestChangesetRefusesAnOutdatedDefinition(t *testing.T) {
	packsDir, err := filepath.Abs(filepath.Join("..", "..", "..", "..", "packs"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENNEKO_PACKS_DIR", packsDir)
	f, db := memoryFront(t)
	a := f.API
	ctx := context.Background()
	seedRiver(t, db, f)
	shop := &fakeMagento{products: map[string]map[string]any{"SKU-1": {"sku": "SKU-1", "name": "Old"}}}
	srv := httptest.NewServer(shop)
	defer srv.Close()
	graphqlURL := srv.URL + "/api/v1/graphql"
	const sourceID = "52222222-2222-4222-8222-222222222222"
	seed(t, db, `insert into data_source (id, org_id, kind, name, graphql_url, mcp_url, auth_mode, is_default, enabled)
		values ($1, 'org', 'graphjin', 'magento', $2, $3, 'jwt', true, true)`, sourceID, graphqlURL, srv.URL+"/api/v1/mcp")
	cfg, _ := json.Marshal(map[string]any{"magento.base_url": srv.URL + "/", "magento.store_code": "default",
		"_runtime": map[string]any{"source": map[string]any{"id": sourceID, "graphqlUrl": graphqlURL, "authMode": "jwt"}}})
	const installID = "51111111-1111-4111-8111-111111111111"
	seed(t, db, `insert into pack_install (id, org_id, pack_id, version, status, manifest_hash, config, installed_at)
		values ($2, 'org', 'magento', '0.3.1', 'installed', 'h', $1::jsonb, now())`, string(cfg), installID)
	if err := secrets.Write(secrets.Store{"pack.magento": {"MAGENTO_INTEGRATION_TOKEN": "magento-secret-token"}}, a.SecretsDir); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"magento.manage_catalog", "magento.financial_handoff"} {
		def := magentoPackAction(t, kind)
		adapter := def["adapter"].(map[string]any)
		if kind == "magento.manage_catalog" {
			adapter["kind"] = "magento_changeset"
			for _, op := range adapter["operations"].(map[string]any) {
				delete(op.(map[string]any), "effect")
				delete(op.(map[string]any), "confirm")
			}
		} else {
			adapter["kind"] = "magento_financial_handoff"
			delete(adapter, "handoffKinds")
		}
		for _, k := range []string{"roles", "readPrefix", "receipt", "legacyKinds"} {
			delete(adapter, k)
		}
		raw, _ := json.Marshal(def)
		seed(t, db, `insert into pack_action_definition (org_id, kind, description, definition, definition_hash, readiness, enabled)
			values ('org', $1, $1, $2::jsonb, 'h', 'ready', true)`, kind, string(raw))
		seed(t, db, `insert into pack_artifact (pack_install_id, org_id, artifact_kind, artifact_key, target_ref, desired_hash, last_applied_hash, ownership, readiness)
			values ($1, 'org', 'action', $2, $2, 'h', 'h', 'managed', 'ready')`, installID, kind)
	}
	seed(t, db, `insert into pack_domain_control (org_id, pack_id, domain, risk_class, enabled, auto_execute, caps) values ('org', 'magento', 'catalog', 2, true, false, '{}')`)
	const want = "Update the Magento pack to continue. An admin can do this at Admin, Settings, Packs."

	in, _ := jsParse([]byte(`{"orgId":"org","scope":"external","kind":"magento.manage_catalog","status":"pending_approval","summary":"Rename product",
		"actorUserId":"member","actorRole":"member","actorBackend":"ax","payload":{"operation":"product_update","scope":{"store":"default"},
		"idempotency_key":"rename-sku-1","rows":[{"entity_ref":"SKU-1","path":{"sku":"SKU-1"},"body":{"product":{"name":"New"}}}]}}`))
	if _, err := a.createActionRequestInGo(ctx, in.(*jsObj)); err == nil || err.Error() != want {
		t.Errorf("prepare: %v", err)
	}
	if got := rowText(t, db, `select count(*)::text from action_changeset`); got != "0" {
		t.Errorf("a change set was stored: %s", got)
	}

	const reqID, changesetID = "cccccccc-0000-4000-8000-000000000001", "dddddddd-0000-4000-8000-000000000001"
	seed(t, db, `insert into action_request (id, org_id, scope, kind, status, payload, approved_by_user_id, approved_at) values
		($1, 'org', 'external', 'magento.manage_catalog', 'approved', $2::jsonb, 'admin', now())`, reqID, `{"changeset_id":"`+changesetID+`"}`)
	seed(t, db, `insert into action_changeset (id, org_id, action_request_id, domain, operation_id, risk_class, idempotency_key, status)
		values ($1, 'org', $2, 'catalog', 'product_update', 2, 'rename-sku-1', 'approved')`, changesetID, reqID)
	req, err := a.loadActionRequestRecord(ctx, "org", reqID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.executeChangeset(ctx, req); err == nil || err.Error() != want {
		t.Errorf("run: %v", err)
	}
	if len(shop.calls) != 0 {
		t.Errorf("the store got a write: %v", shop.calls)
	}

	handoff, err := jsParse([]byte(`{"handoff_kind":"refund","entity_ref":"order-1","draft":{},"evidence":{}}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Kind, req.Payload = "magento.financial_handoff", handoff.(*jsObj)
	if _, err := a.executePackHandoff(ctx, req); err == nil || err.Error() != want {
		t.Errorf("handoff: %v", err)
	}
}

func TestChangesetWithNoRootPrefixSendsNothing(t *testing.T) {
	packsDir := t.TempDir()
	if err := os.CopyFS(filepath.Join(packsDir, "magento"), os.DirFS(filepath.Join("..", "..", "..", "..", "packs", "magento"))); err != nil {
		t.Fatal(err)
	}
	sources := filepath.Join(packsDir, "magento", "graphjin", "sources.yaml")
	raw, err := os.ReadFile(sources)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(raw), "root_prefix: magento_operator_v2_", `root_prefix: ""`, 1)
	if edited == string(raw) {
		t.Fatal("the source has no root prefix")
	}
	if err := os.WriteFile(sources, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	bundle, err := packs.LoadBundle(filepath.Join(packsDir, "magento"))
	if err != nil {
		t.Fatal(err)
	}
	if err := declarativePackChecks(bundle, map[string]any{}, nil, nil); err == nil || !strings.Contains(err.Error(), "valid root_prefix") {
		t.Errorf("install check: %v", err)
	}
	t.Setenv("OPENNEKO_PACKS_DIR", packsDir)
	f, db := memoryFront(t)
	a := f.API
	ctx := context.Background()
	seedRiver(t, db, f)
	shop := &fakeMagento{products: map[string]map[string]any{"SKU-1": {"sku": "SKU-1", "name": "Old"}}}
	srv := httptest.NewServer(shop)
	defer srv.Close()
	graphqlURL := srv.URL + "/api/v1/graphql"
	const sourceID = "52222222-2222-4222-8222-222222222222"
	seed(t, db, `insert into data_source (id, org_id, kind, name, graphql_url, mcp_url, auth_mode, is_default, enabled)
		values ($1, 'org', 'graphjin', 'magento', $2, $3, 'jwt', true, true)`, sourceID, graphqlURL, srv.URL+"/api/v1/mcp")
	cfg, _ := json.Marshal(map[string]any{"magento.base_url": srv.URL + "/", "magento.store_code": "default",
		"_runtime": map[string]any{"source": map[string]any{"id": sourceID, "graphqlUrl": graphqlURL, "authMode": "jwt"}}})
	const installID = "51111111-1111-4111-8111-111111111111"
	seed(t, db, `insert into pack_install (id, org_id, pack_id, version, status, manifest_hash, config, installed_at)
		values ($2, 'org', 'magento', '0.4.0', 'installed', 'h', $1::jsonb, now())`, string(cfg), installID)
	if err := secrets.Write(secrets.Store{"pack.magento": {"MAGENTO_INTEGRATION_TOKEN": "magento-secret-token"}}, a.SecretsDir); err != nil {
		t.Fatal(err)
	}
	def, _ := json.Marshal(magentoPackAction(t, "magento.manage_catalog"))
	seed(t, db, `insert into pack_action_definition (org_id, kind, description, definition, definition_hash, readiness, enabled)
		values ('org', 'magento.manage_catalog', 'c', $1::jsonb, 'h', 'ready', true)`, string(def))
	seed(t, db, `insert into pack_artifact (pack_install_id, org_id, artifact_kind, artifact_key, target_ref, desired_hash, last_applied_hash, ownership, readiness)
		values ($1, 'org', 'action', 'magento.manage_catalog', 'magento.manage_catalog', 'h', 'h', 'managed', 'ready')`, installID)
	seed(t, db, `insert into pack_domain_control (org_id, pack_id, domain, risk_class, enabled, auto_execute, caps) values ('org', 'magento', 'catalog', 2, true, false, '{}')`)

	in, _ := jsParse([]byte(`{"orgId":"org","scope":"external","kind":"magento.manage_catalog","status":"pending_approval","summary":"Rename product",
		"actorUserId":"member","actorRole":"member","actorBackend":"ax","payload":{"operation":"product_update","scope":{"store":"default"},
		"idempotency_key":"rename-sku-1","rows":[{"entity_ref":"SKU-1","path":{"sku":"SKU-1"},"body":{"product":{"name":"New"}}}]}}`))
	out, err := a.createActionRequestInGo(ctx, in.(*jsObj))
	if err != nil {
		t.Fatal(err)
	}
	reqID := out.vals["id"].(string)
	seed(t, db, `update action_request set status = 'approved', approved_by_user_id = 'admin', approved_at = now() where id = $1::uuid`, reqID)
	_ = a.ActionExecute(ctx, "org", reqID)
	if got := rowText(t, db, `select c.status || '|' || r.status || '|' || r.error from action_changeset c join action_changeset_row r on r.changeset_id = c.id`); got !=
		"failed|failed|OpenNeko did not send this change because the Magento pack names its write operation incorrectly. Ask an admin to update the pack." {
		t.Errorf("change set: %s", got)
	}
	if len(shop.calls) != 0 {
		t.Errorf("the store got a write: %v", shop.calls)
	}
}

func TestChangesetReadSendsTheSourceSignIn(t *testing.T) {
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		_, _ = w.Write([]byte(`{"id":1}`))
	}))
	defer srv.Close()
	values := map[string]string{"shop.key": "k-1"}
	for _, c := range []struct {
		auth         map[string]any
		header, want string
	}{
		{map[string]any{"type": "bearer", "token": "{{secret.shop.key}}"}, "Authorization", "Bearer k-1"},
		{map[string]any{"type": "api_key", "key_name": "X-Api-Key", "key_value": "{{secret.shop.key}}"}, "X-Api-Key", "k-1"},
	} {
		keyName, token, err := changesetAuth(map[string]any{"auth": c.auth}, map[string]any{}, values)
		if err != nil {
			t.Fatal(err)
		}
		rt := &changesetRuntime{packName: "Shop", baseURL: srv.URL, token: token, keyName: keyName, privateHosts: true}
		if _, _, err := changesetGet(context.Background(), rt, srv.URL+"/items/1", time.Second); err != nil {
			t.Fatal(err)
		}
		if got.Get(c.header) != c.want {
			t.Fatalf("%s: %q", c.header, got.Get(c.header))
		}
	}
	if keyName, token, err := changesetAuth(map[string]any{"auth": map[string]any{"type": "api_key", "key_name": "k", "key_in": "query", "key_value": "v"}}, map[string]any{}, values); err != nil || keyName != "" || token != "" {
		t.Fatalf("a query key gave a sign-in: %q %q %v", keyName, token, err)
	}
	noHeader := map[string]any{"auth": map[string]any{"type": "api_key", "key_value": "{{secret.shop.key}}"}}
	if _, token, err := changesetAuth(noHeader, map[string]any{}, values); !errors.Is(err, errKeyWithoutHeader) || token != "" {
		t.Fatalf("a header key with no name was sent: %q %v", token, err)
	}
	if _, _, err := changesetAuthFor("shop", "Shop", noHeader, map[string]any{}, values); err == nil || strings.Contains(err.Error(), "key_name") || !strings.Contains(err.Error(), "The Shop pack cannot send its access key") {
		t.Fatalf("the message for a person: %v", err)
	}
}

func TestChangesetReadFailureUsesPlainWords(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }))
	defer srv.Close()
	rt := &changesetRuntime{packID: "shop", packName: "Shop", baseURL: srv.URL, token: "t", privateHosts: true}
	_, err := readChangesetEntity(context.Background(), rt, &changesetOperation{ReadPath: "/items/{id}"}, jsObjOf("id", "1"), emptyJSObj(), nil)
	if err == nil || err.Error() != "OpenNeko could not read the current record in Shop, so it changed nothing. Check the pack's access, then retry." {
		t.Fatalf("read failure: %v", err)
	}
}

func TestListBodyConfirmsPerItemOnlyWithALookup(t *testing.T) {
	reconciled := jsObjOf("sku", "A", "qty", float64(3))
	body := []any{jsObjOf("sku", "A"), jsObjOf("qty", float64(3))}
	plain := changesetOperation{ReadPath: "/V1/x", EntityType: "product"}
	if changesetConfirmed(&plain, reconciled, body) {
		t.Error("a list body confirmed item by item on an operation with no lookup")
	}
	looked := plain
	looked.Lookup = &changesetLookup{}
	if !changesetConfirmed(&looked, reconciled, body) {
		t.Error("a list body did not confirm item by item on an operation with a lookup")
	}
	body = append(body, jsObjOf("qty", float64(4)))
	if changesetConfirmed(&looked, reconciled, body) {
		t.Error("an item that does not hold confirmed")
	}
}

func TestChangesetDailyMoneyLimitCountsTheDay(t *testing.T) {
	packsDir, err := filepath.Abs(filepath.Join("..", "..", "..", "..", "packs"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENNEKO_PACKS_DIR", packsDir)
	f, db := memoryFront(t)
	a := f.API
	ctx := context.Background()
	shop := &fakeMagento{products: map[string]map[string]any{"SKU-1": {"sku": "SKU-1", "name": "Old", "price": 10.0}}}
	srv := httptest.NewServer(shop)
	defer srv.Close()
	graphqlURL := srv.URL + "/api/v1/graphql"
	const sourceID = "52222222-2222-4222-8222-222222222223"
	seed(t, db, `insert into data_source (id, org_id, kind, name, graphql_url, mcp_url, auth_mode, is_default, enabled)
		values ($1, 'org', 'graphjin', 'magento', $2, $3, 'jwt', true, true)`, sourceID, graphqlURL, srv.URL+"/api/v1/mcp")
	cfg, _ := json.Marshal(map[string]any{"magento.base_url": srv.URL + "/", "magento.store_code": "default", "magento.base_currency": "EUR",
		"_runtime": map[string]any{"source": map[string]any{"id": sourceID, "graphqlUrl": graphqlURL, "authMode": "jwt"}}})
	const installID = "51111111-1111-4111-8111-111111111112"
	seed(t, db, `insert into pack_install (id, org_id, pack_id, version, status, manifest_hash, config, installed_at)
		values ($2, 'org', 'magento', '2.0.0', 'installed', 'h', $1::jsonb, now())`, string(cfg), installID)
	if err := secrets.Write(secrets.Store{"pack.magento": {"MAGENTO_INTEGRATION_TOKEN": "magento-secret-token"}}, a.SecretsDir); err != nil {
		t.Fatal(err)
	}
	def, _ := json.Marshal(magentoPackAction(t, "magento.manage_catalog"))
	seed(t, db, `insert into pack_action_definition (org_id, kind, description, definition, definition_hash, readiness, enabled)
		values ('org', 'magento.manage_catalog', 'c', $1::jsonb, 'h', 'ready', true)`, string(def))
	seed(t, db, `insert into pack_artifact (pack_install_id, org_id, artifact_kind, artifact_key, target_ref, desired_hash, last_applied_hash, ownership, readiness)
		values ($1, 'org', 'action', 'magento.manage_catalog', 'magento.manage_catalog', 'h', 'h', 'managed', 'ready')`, installID)
	seed(t, db, `insert into pack_domain_control (org_id, pack_id, domain, risk_class, enabled, auto_execute, caps) values ('org', 'magento', 'catalog', 2, true, false, '{}')`)
	seed(t, db, `insert into action_changeset (org_id, domain, operation_id, risk_class, status, idempotency_key, projected_exposure, pack_id, created_at)
		values ('org', 'catalog', 'product_update', 1, 'applied', 'earlier-change', 14990, 'magento', now() - interval '2 hours')`)
	create := func(key string) error {
		in, _ := jsParse([]byte(`{"orgId":"org","scope":"external","kind":"magento.manage_catalog","status":"pending_approval","summary":"Price","actorUserId":"member","actorRole":"member","actorBackend":"ax","payload":` +
			`{"operation":"product_update","scope":{"store":"default"},"idempotency_key":"` + key + `","rows":[{"entity_ref":"SKU-1","path":{"sku":"SKU-1"},"body":{"product":{"price":30}}}]}}`))
		_, err := a.createActionRequestInGo(ctx, in.(*jsObj))
		return err
	}
	if err := create("price-sku-1-a"); err == nil || !strings.Contains(err.Error(), "The changes of one day may move "+changeMoney(15000, "EUR")+" at most.") {
		t.Fatalf("a change over the daily limit: %v", err)
	}
	seed(t, db, `update action_changeset set created_at = now() - interval '25 hours' where idempotency_key = 'earlier-change'`)
	if err := create("price-sku-1-b"); err != nil {
		t.Fatalf("a change after the day passed: %v", err)
	}
}
