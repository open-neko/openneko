package webfront

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/open-neko/neko/apps/openneko/internal/testpg"
)

type packRequest struct {
	method, uri, contentType, actor, body string
}

type packWorker struct {
	mu     sync.Mutex
	calls  []packRequest
	status int
	reply  string
}

func (p *packWorker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, packRequest{r.Method, r.URL.RequestURI(), r.Header.Get("Content-Type"), r.Header.Get("X-OpenNeko-Actor"), string(body)})
	w.WriteHeader(p.status)
	_, _ = w.Write([]byte(p.reply))
}

func (p *packWorker) take() []packRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	calls := p.calls
	p.calls = nil
	return calls
}

func packFront(t *testing.T) (*Front, *packWorker) {
	db := testpg.Migrated(t)
	seedOrg(t, db)
	wk := &packWorker{status: 200, reply: `{"ok":true}`}
	srv := httptest.NewServer(wk)
	t.Cleanup(srv.Close)
	g := newGate(t)
	seedSignInSecrets(t, g.SecretsDir, liveScalekit)
	g.DB = db
	return &Front{
		App:  fstest.MapFS{"index.html": {Data: []byte("app")}},
		Gate: g,
		API:  &API{Gate: g, DB: db, Version: "5.0.0", PublicURL: "https://neko.example", SecretsDir: g.SecretsDir},
	}, wk
}

func TestAdminPacksAdminOnly(t *testing.T) {
	f, wk := packFront(t)
	for _, c := range []struct{ method, path, body string }{
		{"GET", "/api/v1/admin/packs", ""},
		{"POST", "/api/v1/admin/packs/upload", "ZIP"},
		{"GET", "/api/v1/admin/packs/magento/status", ""},
		{"POST", "/api/v1/admin/packs/magento/install", `{}`},
		{"GET", "/api/v1/admin/packs/magento/controls", ""},
		{"POST", "/api/admin/packs/magento/controls", `{}`},
	} {
		header := map[string]string{"Content-Type": "application/zip"}
		for k, v := range sessionCookie("member") {
			header[k] = v
		}
		if w := call(f, c.method, c.path, c.body, header); w.Code != 403 || strings.TrimSpace(w.Body.String()) != `{"error":"admin only"}` {
			t.Errorf("%s %s as a member: %d %s", c.method, c.path, w.Code, w.Body.String())
		}
		if w := call(f, c.method, c.path, c.body, nil); w.Code == 200 || w.Code == 201 {
			t.Errorf("%s %s as anonymous: %d %s", c.method, c.path, w.Code, w.Body.String())
		}
	}
	if calls := wk.take(); len(calls) != 0 {
		t.Errorf("worker calls: %v", calls)
	}
}

func TestAdminPackRelay(t *testing.T) {
	f, wk := packFront(t)
	admin := sessionCookie("admin")
	wk.reply = `{"packId":"magento","status":"ready"}`
	if w := call(f, "GET", "/api/v1/admin/packs/magento/doctor?version=1.2.0+rc", "", admin); w.Code != 200 || decode(t, w)["status"] != "blocked" {
		t.Errorf("doctor: %d %s", w.Code, w.Body.String())
	}
	if calls := wk.take(); len(calls) != 0 {
		t.Errorf("doctor calls the worker: %v", calls)
	}
	for _, p := range []string{"/api/v1/admin/packs/magento/erase", "/api/v1/admin/packs/Magento/status", "/api/v1/admin/packs/magento/install"} {
		if w := call(f, "GET", p, "", admin); w.Code != 404 || w.Body.String() != `{"error":"unknown pack operation"}` {
			t.Errorf("GET %s: %d %s", p, w.Code, w.Body.String())
		}
	}
	if w := call(f, "POST", "/api/v1/admin/packs/magento/doctor", `{}`, admin); w.Code != 404 {
		t.Errorf("POST doctor: %d", w.Code)
	}
	if calls := wk.take(); len(calls) != 0 {
		t.Errorf("worker calls for unknown operations: %v", calls)
	}
}

func TestAdminPackWrites(t *testing.T) {
	f, wk := packFront(t)
	admin := sessionCookie("admin")
	for _, action := range []string{"install", "configure", "upgrade"} {
		w := call(f, "POST", "/api/v1/admin/packs/magento/"+action, `{"actorUserId":"forged","inputs":{"database.host":"db"}}`, admin)
		if d, _ := decode(t, w)["diagnostic"].(map[string]any); w.Code != 400 || d["phase"] != action || len(wk.take()) != 0 {
			t.Errorf("Magento %s stays in Go: %d %s", action, w.Code, w.Body.String())
		}
	}
	for _, action := range []string{"install", "configure", "upgrade"} {
		w := call(f, "POST", "/api/v1/admin/packs/service-health/"+action, `{"version":"0.1.0","reviewHash":"exact-review","idempotencyKey":"k-1"}`, admin)
		if d, _ := decode(t, w)["diagnostic"].(map[string]any); w.Code != 400 || d["phase"] != action || len(wk.take()) != 0 {
			t.Errorf("%s stays in Go: %d %s", action, w.Code, w.Body.String())
		}
	}
	if w := call(f, "POST", "/api/v1/admin/packs/magento/configure", "", admin); w.Code != 400 || !strings.Contains(w.Body.String(), "must be installed") || len(wk.take()) != 0 {
		t.Errorf("empty body: %d %s", w.Code, w.Body.String())
	}
	if w := call(f, "POST", "/api/v1/admin/packs/magento/uninstall", "", admin); w.Code != 400 || !strings.Contains(w.Body.String(), "pack magento is not installed") || len(wk.take()) != 0 {
		t.Errorf("uninstall goes to Go: %d %s", w.Code, w.Body.String())
	}
	for _, c := range []struct {
		path, body string
		code       int
		message    string
	}{
		{"/api/v1/admin/packs/magento/install", "{broken", 400, "request body must be valid JSON"},
		{"/api/v1/admin/packs/magento/install", "[1]", 400, "request body must be an object"},
		{"/api/v1/admin/packs/magento/install", "null", 400, "request body must be an object"},
		{"/api/v1/admin/packs/magento/install", `{"v":"` + strings.Repeat("x", 65<<10) + `"}`, 413, "request is too large"},
		{"/api/v1/admin/packs/magento/controls", "{broken", 400, "request body must be valid JSON"},
		{"/api/v1/admin/packs/magento/controls", `{"v":"` + strings.Repeat("x", 65<<10) + `"}`, 413, "request is too large"},
	} {
		r := httptest.NewRequest("POST", c.path, io.NopCloser(strings.NewReader(c.body)))
		r.ContentLength = -1
		for k, v := range admin {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		f.ServeHTTP(w, r)
		if w.Code != c.code || decode(t, w)["error"] != c.message {
			t.Errorf("%s %.20q: %d %s", c.path, c.body, w.Code, w.Body.String())
		}
	}
	if calls := wk.take(); len(calls) != 0 {
		t.Errorf("worker calls for refused bodies: %d", len(calls))
	}
}

func TestPackControls(t *testing.T) {
	t.Setenv("OPENNEKO_PACKS_DIR", filepath.Join("..", "..", "..", "..", "packs"))
	f, wk := packFront(t)
	admin := sessionCookie("admin")
	ctx := context.Background()
	db := f.API.DB

	seed(t, db, `insert into pack_domain_control (org_id, pack_id, domain, risk_class, enabled, auto_execute, caps, scope) values
		('org', 'magento', 'catalog', 2, true, false, '{"maxRowsPerChangeset":50,"maxDailyAutoActions":10,"skuCooldownSeconds":3600}'::jsonb, '{"storeCode":"all"}'::jsonb),
		('org', 'magento', 'promotions', 1, false, false, '{"maxRowsPerChangeset":10,"maxDiscountPercent":25}'::jsonb, '{}'::jsonb)`)
	seed(t, db, `insert into pack_action_definition (org_id, kind, definition, definition_hash, enabled, readiness, readiness_reason) values
		('org', 'magento.manage_catalog', '{"kind":"magento.manage_catalog","domain":"catalog","adapter":{"kind":"magento_changeset","operations":{"product_update":{"operationId":"magentoUpdateProduct","defaultClass":2,"reversible":true,"resultMode":"sync"}}}}'::jsonb, 'h1', true, 'ready', 'ready'),
		('org', 'magento.financial_handoff', '{"kind":"magento.financial_handoff","domain":"orders","adapter":{"kind":"magento_financial_handoff"}}'::jsonb, 'h2', true, 'ready', 'ready')`)
	var csID string
	if err := db.QueryRow(ctx, `insert into action_changeset (org_id, domain, scope, operation_id, risk_class, status, summary, idempotency_key, cap_snapshot, pack_id)
		values ('org', 'catalog', '{"storeCode":"all"}'::jsonb, 'product_update', 2, 'applied', 'Update price', 'idem-key-1234', '{}'::jsonb, 'magento') returning id::text`).Scan(&csID); err != nil {
		t.Fatal(err)
	}
	seed(t, db, `insert into action_changeset (org_id, domain, scope, operation_id, risk_class, status, summary, idempotency_key, cap_snapshot, pack_id)
		values ('org', 'catalog', '{}'::jsonb, 'item_update', 2, 'applied', 'Other pack', 'idem-key-5678', '{}'::jsonb, 'ledger')`)
	seed(t, db, `insert into action_changeset_row (changeset_id, row_index, entity_ref, operation_id, before_image, expected_current, after_image, status)
		values ($1, 0, 'SKU-1', 'product_update', '{"price":100}'::jsonb, '{"price":100}'::jsonb, '{"product":{"price":105}}'::jsonb, 'applied')`, csID)
	seed(t, db, `insert into pack_handoff (org_id, pack_id, kind, entity_ref, status, draft, evidence)
		values ('org', 'magento', 'online_refund', '000000101', 'ready_for_human', '{"amount":50}'::jsonb, '{"reason":"damaged"}'::jsonb)`)

	w := call(f, "GET", "/api/v1/admin/packs/magento/controls", "", admin)
	if w.Code != 200 {
		t.Fatalf("GET controls: %d %s", w.Code, w.Body.String())
	}
	got := decode(t, w)
	controls := got["controls"].([]any)
	if len(controls) != 2 || controls[0].(map[string]any)["domain"] != "catalog" ||
		controls[0].(map[string]any)["readiness"] != "ready" ||
		controls[0].(map[string]any)["readinessMessage"] != "Changes can run under the configured store limits." ||
		controls[1].(map[string]any)["domain"] != "promotions" ||
		controls[1].(map[string]any)["readiness"] != "blocked" ||
		controls[1].(map[string]any)["readinessReason"] != "change_access_unavailable" {
		t.Fatalf("controls %v", controls)
	}
	ops := got["operations"].([]any)
	if len(ops) != 1 || ops[0].(map[string]any)["name"] != "product_update" ||
		ops[0].(map[string]any)["executionMode"] != "controlled_automation_eligible" {
		t.Fatalf("operations %v", ops)
	}
	activity := got["activity"].([]any)
	if len(activity) != 2 {
		t.Fatalf("activity %v", activity)
	}

	// Enable autoExecute and update cap on catalog.
	w = call(f, "POST", "/api/v1/admin/packs/magento/controls",
		`{"action":"update_domain","domain":"catalog","autoExecute":true,"caps":{"maxRowsPerChangeset":25},"actorUserId":"forged"}`, admin)
	if w.Code != 200 {
		t.Fatalf("POST update_domain: %d %s", w.Code, w.Body.String())
	}
	var updatedBy string
	if err := db.QueryRow(ctx, `select updated_by_user_id from pack_domain_control where org_id = 'org' and pack_id = 'magento' and domain = 'catalog'`).Scan(&updatedBy); err != nil || updatedBy != "admin" {
		t.Errorf("updated_by_user_id = %q (%v)", updatedBy, err)
	}

	// Reject autoExecute on Class 1 domain.
	w = call(f, "POST", "/api/v1/admin/packs/magento/controls",
		`{"action":"update_domain","domain":"promotions","autoExecute":true}`, admin)
	if w.Code != 400 || decode(t, w)["error"] != "Automatic execution is not available for this Magento domain" ||
		decode(t, w)["diagnostic"].(map[string]any)["phase"] != "controls" {
		t.Errorf("promotions autoExecute: %d %s", w.Code, w.Body.String())
	}

	// Create automatic rule.
	w = call(f, "POST", "/api/v1/admin/packs/magento/controls",
		`{"action":"create_rule","name":"Low stock","instruction":"Update copy","domain":"catalog","actionKind":"magento.manage_catalog","dailyCap":5,"cooldownSeconds":600,"enabled":true}`, admin)
	if w.Code != 200 {
		t.Fatalf("POST create_rule: %d %s", w.Code, w.Body.String())
	}
	rules := decode(t, w)["rules"].([]any)
	if len(rules) != 1 || rules[0].(map[string]any)["name"] != "Low stock" || rules[0].(map[string]any)["enabled"] != true {
		t.Fatalf("rules %v", rules)
	}
	ruleID := rules[0].(map[string]any)["id"].(string)

	// Exceed daily cap ceiling.
	w = call(f, "POST", "/api/v1/admin/packs/magento/controls",
		`{"action":"create_rule","name":"Too high","instruction":"Update copy","domain":"catalog","actionKind":"magento.manage_catalog","dailyCap":15,"cooldownSeconds":600,"enabled":true}`, admin)
	if w.Code != 400 || decode(t, w)["error"] != "Rule daily cap exceeds the domain ceiling of 10" {
		t.Errorf("cap ceiling: %d %s", w.Code, w.Body.String())
	}

	// Suspend rule.
	w = call(f, "POST", "/api/v1/admin/packs/magento/controls",
		`{"action":"set_rule_status","ruleId":"`+ruleID+`","enabled":false}`, admin)
	if w.Code != 200 {
		t.Fatalf("POST set_rule_status: %d %s", w.Code, w.Body.String())
	}
	rules = decode(t, w)["rules"].([]any)
	if rules[0].(map[string]any)["enabled"] != false || rules[0].(map[string]any)["suspendedReason"] != "suspended_by_admin" {
		t.Errorf("suspended rule %v", rules[0])
	}

	if pack := got["pack"].(map[string]any); pack["id"] != "magento" || pack["name"] != "Magento" {
		t.Errorf("pack %v", pack)
	}
	if page, ok := got["page"].(map[string]any); !ok || page["title"] != "Store operations" || got["areas"].(map[string]any)["catalog"] != "Catalog" {
		t.Errorf("page %v areas %v", got["page"], got["areas"])
	}
	if controls[0].(map[string]any)["ruleAction"] != "magento.manage_catalog" || controls[1].(map[string]any)["ruleAction"] != nil {
		t.Errorf("rule actions %v", controls)
	}
	for body, message := range map[string]string{
		`{"action":"update_domain","domain":"payments","enabled":true}`:                                                               "unknown Magento change domain",
		`{"action":"update_domain","domain":"catalog","caps":{"maxRefund":5}}`:                                                        "unknown Magento cap maxRefund",
		`{"action":"update_domain","domain":"catalog","caps":{"maxRowsPerChangeset":-1}}`:                                             "Magento cap maxRowsPerChangeset must be non-negative",
		`{"action":"create_rule","name":"Other","instruction":"x","domain":"catalog","actionKind":"slack.post_message","dailyCap":1}`: "Magento automatic rule action does not belong to this domain",
		`{"action":"drop_table"}`: "unknown Magento controls action",
	} {
		if w := call(f, "POST", "/api/v1/admin/packs/magento/controls", body, admin); w.Code != 400 || decode(t, w)["error"] != message {
			t.Errorf("%s: %d %s", body, w.Code, w.Body.String())
		}
	}
	if w := call(f, "POST", "/api/v1/admin/packs/slack/controls", `{"action":"update_domain","domain":"catalog","enabled":true}`, admin); w.Code != 400 || decode(t, w)["error"] != "unknown Slack change domain" {
		t.Errorf("slack domain: %d %s", w.Code, w.Body.String())
	}
	var enabled bool
	if err := db.QueryRow(ctx, `select enabled from pack_domain_control where org_id = 'org' and pack_id = 'magento' and domain = 'catalog'`).Scan(&enabled); err != nil || !enabled {
		t.Errorf("catalog enabled = %v (%v)", enabled, err)
	}
	if w := call(f, "GET", "/api/v1/admin/packs/magento/status", "", admin); w.Code == 200 && decode(t, w)["controls"] != nil {
		t.Errorf("status route answered as controls: %s", w.Body.String())
	}

	if calls := wk.take(); len(calls) != 0 {
		t.Errorf("worker should not be called for pack controls: %v", calls)
	}
}

func TestAdminPackUpload(t *testing.T) {
	f, wk := packFront(t)
	upload := func(contentType, body string) *httptest.ResponseRecorder {
		header := map[string]string{"Content-Type": contentType, "X-OpenNeko-Actor": "forged"}
		for k, v := range sessionCookie("admin") {
			header[k] = v
		}
		return call(f, "POST", "/api/v1/admin/packs/upload", body, header)
	}
	if w := upload("application/json", "ZIP"); w.Code != 415 || w.Body.String() != `{"error":"Choose a ZIP pack archive."}` {
		t.Errorf("wrong type: %d %s", w.Code, w.Body.String())
	}
	if w := upload("application/zip", strings.Repeat("x", 16<<20+1)); w.Code != 413 || w.Body.String() != `{"error":"request is too large"}` {
		t.Errorf("too large: %d %s", w.Code, w.Body.String())
	}
	if calls := wk.take(); len(calls) != 0 {
		t.Fatalf("worker calls before a valid upload: %d", len(calls))
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if w := upload("application/zip; charset=binary", "ZIP"); w.Code != 400 || decode(t, w)["diagnostic"].(map[string]any)["phase"] != "upload" {
		t.Errorf("upload of a file that is not a ZIP: %d %s", w.Code, w.Body.String())
	}
	if calls := wk.take(); len(calls) != 0 {
		t.Errorf("worker calls for an upload: %v", calls)
	}
	t.Setenv("OPENNEKO_PACKS_DIR", t.TempDir())
	original, err := zip.NewReader(strings.NewReader(servicePackZip(t, nil)), int64(len(servicePackZip(t, nil))))
	if err != nil {
		t.Fatal(err)
	}
	var renamed bytes.Buffer
	zw := zip.NewWriter(&renamed)
	for _, file := range original.File {
		header := file.FileHeader
		header.Name = "magento" + strings.TrimPrefix(header.Name, "service-health")
		out, _ := zw.CreateHeader(&header)
		in, _ := file.Open()
		_, _ = io.Copy(out, in)
		in.Close()
	}
	_ = zw.Close()
	if w := upload("application/zip", renamed.String()); w.Code != 400 || !strings.Contains(w.Body.String(), "reserved for a first-party pack") {
		t.Errorf("an upload took a built-in id with no packs folder: %d %s", w.Code, w.Body.String())
	}
}
