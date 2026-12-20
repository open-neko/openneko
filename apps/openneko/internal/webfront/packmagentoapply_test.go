package webfront

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"gopkg.in/yaml.v3"

	"github.com/open-neko/neko/apps/openneko/internal/gjstore"
	"github.com/open-neko/neko/apps/openneko/internal/gjstore/gjstoretest"
	"github.com/open-neko/neko/apps/openneko/internal/packs"
)

func magentoTestBundle(t *testing.T) *packs.Bundle {
	t.Helper()
	bundle, err := packs.LoadBundle(filepath.Join("..", "..", "..", "..", "packs", "magento"))
	if err != nil {
		t.Fatal(err)
	}
	return bundle
}

type magentoTestDB struct {
	host, database, username, password, baseURL string
	port                                        float64
}

func magentoProbe(t *testing.T, bundle *packs.Bundle, id string) packs.Probe {
	t.Helper()
	for _, probe := range bundle.Probes.Probes {
		if probe.ID == id {
			return probe
		}
	}
	t.Fatalf("the pack declares no probe %s", id)
	return packs.Probe{}
}

func magentoRequiredTables(t *testing.T) []string {
	t.Helper()
	return magentoProbe(t, magentoTestBundle(t), "magento-table-prefix").Tables
}

func magentoTestStore(t *testing.T) (magentoTestDB, func(string)) {
	t.Helper()
	dsn := os.Getenv("OPENNEKO_TEST_MAGENTO_MYSQL")
	if dsn == "" {
		t.Skip("OPENNEKO_TEST_MAGENTO_MYSQL is not set (a root DSN of a MySQL 8 or MariaDB 10.6+ server)")
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MultiStatements = true
	connector, _ := mysql.NewConnector(cfg)
	root := sql.OpenDB(connector)
	t.Cleanup(func() { root.Close() })
	name := fmt.Sprintf("magento_%d", time.Now().UnixNano())
	exec := func(stmt string) {
		t.Helper()
		if _, err := root.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	exec("CREATE DATABASE " + name)
	t.Cleanup(func() {
		_, _ = root.Exec("DROP DATABASE " + name)
		_, _ = root.Exec("DROP USER IF EXISTS '" + name + "'@'%'")
	})
	for _, table := range magentoRequiredTables(t) {
		exec(fmt.Sprintf("CREATE TABLE %s.m2_%s (id INT)", name, table))
	}
	exec(fmt.Sprintf("CREATE TABLE %s.m2_admin_user (id INT)", name))
	exec(fmt.Sprintf("DROP TABLE %[1]s.m2_store; CREATE TABLE %[1]s.m2_store (store_id INT, code VARCHAR(32), website_id INT, group_id INT, name VARCHAR(64), is_active INT)", name))
	exec(fmt.Sprintf("INSERT INTO %s.m2_store VALUES (0, 'admin', 0, 0, 'Admin', 1), (1, 'default', 1, 1, 'Default', 1), (2, 'de', 1, 2, 'DE', 1), (3, 'old', 1, 3, 'Old', 0)", name))
	exec(fmt.Sprintf("CREATE TABLE %s.m2_core_config_data (scope VARCHAR(8), scope_id INT, path VARCHAR(255), value TEXT)", name))
	exec(fmt.Sprintf("DROP TABLE %[1]s.m2_cron_schedule; CREATE TABLE %[1]s.m2_cron_schedule (job_code VARCHAR(255), status VARCHAR(16), executed_at DATETIME)", name))
	exec(fmt.Sprintf("CREATE USER '%[1]s'@'%%' IDENTIFIED BY 'pw'; GRANT SELECT ON %[1]s.* TO '%[1]s'@'%%'", name))
	host, port, _ := net.SplitHostPort(cfg.Addr)
	var portNumber float64
	_, _ = fmt.Sscan(port, &portNumber)
	return magentoTestDB{host: host, port: portNumber, database: name, username: name, password: "pw", baseURL: "https://shop.test"}, exec
}

func magentoTestShop(status map[string]int) *http.Client {
	return &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		body, code := "{}", 200
		if r.URL.Path == "/magento_version" {
			body = "Magento/2.4.7 (Community)"
		}
		for part, c := range status {
			if strings.Contains(r.URL.Path, part) {
				code = c
			}
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: r}, nil
	})}
}

type magentoGraphjin struct {
	mu       sync.Mutex
	applies  []string
	queries  []string
	catalogs int
	tables   []catalogRow
}

func (g *magentoGraphjin) server(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body struct{ Query string }
		_ = json.Unmarshal(raw, &body)
		reply := func(v any) { _ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"gj_config": v}}) }
		g.mu.Lock()
		defer g.mu.Unlock()
		switch {
		case strings.Contains(body.Query, "gj_catalog"):
			g.catalogs++
			tables := g.tables
			if tables == nil {
				tables = []catalogRow{{ID: "main.customers", DatabaseName: ptr("main"), TableName: ptr("customers")}}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"gj_catalog": tables}})
		case strings.Contains(body.Query, "PackGraphjinTarget"):
			reply(map[string]any{"serv": map[string]any{"production": false, "auth": map[string]any{"type": "jwt"}}})
		case strings.Contains(body.Query, "PackConfigRevision_"):
			reply(map[string]any{"catalog_revision": strings.Repeat("a", 64), "sources": `[]`, "tables": []any{}, "relationships": []any{}})
		case strings.Contains(body.Query, `mode: "preview"`):
			reply(map[string]any{"valid": true, "preview_id": "p1"})
		case strings.Contains(body.Query, `mode: "apply"`):
			g.applies = append(g.applies, body.Query)
			reply(map[string]any{"applied": true, "catalog_revision": "c2"})
		case strings.Contains(body.Query, "protect_code"):
			g.queries = append(g.queries, body.Query)
			_, _ = io.WriteString(w, `{"errors":[{"message":"column blocked"}]}`)
		case strings.Contains(body.Query, "sales_order"):
			g.queries = append(g.queries, body.Query)
			_, _ = io.WriteString(w, `{"data":{"sales_order":[]}}`)
		default:
			_, _ = io.WriteString(w, `{"errors":[{"message":"unexpected"}]}`)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestMagentoPackApplyRoute(t *testing.T) {
	store, exec := magentoTestStore(t)
	exec(fmt.Sprintf("INSERT INTO %s.m2_core_config_data VALUES ('default', 0, 'currency/options/base', 'EUR'), ('default', 0, 'general/locale/timezone', 'Europe/Berlin')", store.database))
	f, wk, admin := packCatalogFront(t)
	t.Setenv("HOME", t.TempDir())
	if err := os.WriteFile(filepath.Join(f.API.SecretsDir, "secret-key"), []byte("magento-test-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	configFile := filepath.Join(dir, "prod.yml")
	t.Setenv("OPENNEKO_GRAPHJIN_CONFIG", configFile)
	gjStore := storeDocument(t, f.API, "sources: []\ntables: []\n")
	gj := &magentoGraphjin{}
	srv := gj.server(t)
	t.Setenv("OPENNEKO_BUILTIN_GRAPHJIN_URL", srv.URL)
	seed(t, f.API.DB, `insert into data_source (org_id, kind, name, graphql_url, enabled, is_default, auth_mode)
		values ('org', 'graphjin', 'GJ', $1, true, true, 'jwt')`, srv.URL)
	old := packProbeClient
	packProbeClient = magentoTestShop(map[string]int{"/cmsPage/": 403})
	t.Cleanup(func() { packProbeClient = old })

	body, _ := json.Marshal(map[string]any{
		"idempotencyKey": "m1",
		"inputs": map[string]any{"database.host": store.host, "database.port": store.port, "database.name": store.database,
			"magento.base_url": store.baseURL, "magento.store_code": "all"},
		"secrets": map[string]any{"database.analytics_username": store.username, "database.analytics_password": store.password,
			"magento.integration_token": "tok-1"},
	})
	w := call(f, "POST", "/api/v1/admin/packs/magento/install", string(body), admin)
	if w.Code != 200 || decode(t, w)["status"] != "installed" {
		t.Fatalf("install: %d %s", w.Code, w.Body.String())
	}
	if calls := wk.take(); len(calls) != 0 {
		t.Errorf("the worker was called: %v", calls)
	}
	scalar := func(q string) string {
		t.Helper()
		var out string
		if err := f.API.DB.QueryRow(context.Background(), q).Scan(&out); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return out
	}
	if got := scalar(`select config->>'magentoVersion' || ',' || (config->>'database.type') || ',' || (config->>'magento.table_prefix') || ',' ||
		(config->>'magento.base_currency') || ',' || (config->>'magento.timezone') from pack_install where pack_id = 'magento'`); got != "2.4.7,"+
		strings.Split(got, ",")[1]+",m2_,EUR,Europe/Berlin" || !strings.Contains("mysql mariadb", strings.Split(got, ",")[1]) {
		t.Errorf("config %s", got)
	}
	if got := scalar(`select string_agg(domain || '=' || enabled::text || ':' || risk_class::text, ',' order by domain) from pack_domain_control where pack_id = 'magento'`); got !=
		"catalog=true:2,content=true:2,customers=false:1,inventory=true:2,orders=true:2,promotions=true:1" {
		t.Errorf("controls %s", got)
	}
	if got := scalar(`select (caps->>'maxStoreCredit') || ',' || jsonb_array_length(scope->'stores')::text || ',' || (scope->'stores'->1->>'code')
		from pack_domain_control where pack_id = 'magento' and domain = 'catalog'`); got != "50,2,de" {
		t.Errorf("caps and scope %s", got)
	}
	if got := scalar(`select count(*)::text from pack_attribute_classification where pack_id = 'magento' and pack_default and reviewed`); got != fmt.Sprint(len(magentoTestBundle(t).Controls.Classifications)) {
		t.Errorf("classifications %s", got)
	}
	if got := scalar(`select (definition_json->'execution'->'runtime'->>'storeIds') || ',' || (definition_json->'execution'->'runtime'->>'currency')
		from metric where slug = (select slug from metric limit 1)`); got != "[1, 2],EUR" {
		t.Errorf("metric runtime %s", got)
	}
	if got := scalar(`select variables_json->'storeIds'->>'value' from watcher limit 1`); got != "[1, 2]" {
		t.Errorf("watcher variables %s", got)
	}
	if got := scalar(`select string_agg(kind || '=' || readiness || ':' || coalesce(readiness_reason, ''), ',' order by kind) from pack_action_definition
		where kind in ('magento.manage_content', 'magento.manage_catalog', 'magento.manage_customers', 'magento.financial_handoff')`); got !=
		"magento.financial_handoff=ready:,magento.manage_catalog=ready:,magento.manage_content=blocked:acl_missing,magento.manage_customers=blocked:domain_disabled" {
		t.Errorf("actions %s", got)
	}
	if got := scalar(`select readiness || ',' || readiness_reason from pack_artifact where artifact_key = 'source.magento_operator'`); got != "blocked,operator:operator:acl_missing" {
		t.Errorf("operator source %s", got)
	}
	if got := scalar(`select readiness || ',' || readiness_reason from pack_artifact where artifact_kind = 'action' and target_ref like '%manage_catalog%'`); got != "ready,operator:catalog:ready" {
		t.Errorf("catalog action receipt %s", got)
	}
	if got := scalar(`select count(*)::text from pack_artifact where readiness = 'ready' and readiness_reason is null`); got == "0" {
		t.Error("no plain artifact")
	}
	raw := []byte(gjstoretest.Document(t, gjStore))
	var written struct {
		Sources []map[string]any
		Tables  []map[string]any
	}
	if err := yaml.Unmarshal(raw, &written); err != nil {
		t.Fatal(err)
	}
	names := map[string]map[string]any{}
	for _, s := range written.Sources {
		names[s["name"].(string)] = s
	}
	analytics, operator := names["magento_analytics"], names["magento_operator"]
	if analytics == nil || operator == nil || operator["read_only"] != false {
		t.Fatalf("sources %v", written.Sources)
	}
	if blocked := fmt.Sprint(analytics["access"].(map[string]any)["blocked_tables"]); !strings.Contains(blocked, "m2_admin_user") || strings.Contains(blocked, "m2_sales_order ") {
		t.Errorf("blocked tables %s", blocked)
	}
	var order map[string]any
	for _, table := range written.Tables {
		if table["name"] == "sales_order" {
			order = table
		}
	}
	if order == nil || order["table"] != "m2_sales_order" || fmt.Sprint(order["blocklist"]) != "[protect_code]" {
		t.Errorf("tables %v", written.Tables)
	}
	if len(gj.applies) != 0 || len(gj.queries) != 3 || gj.catalogs == 0 {
		t.Errorf("live applies %d smoke %d table lists %d", len(gj.applies), len(gj.queries), gj.catalogs)
	}
	history, err := gjStore.History(context.Background(), 10)
	if err != nil || len(history) != 2 || history[0].Actor != "pack" || history[0].Reason != "pack magento applied" {
		t.Errorf("stored versions %+v %v", history, err)
	}

	w = call(f, "GET", "/api/v1/admin/packs/magento/plan", "", admin)
	for _, e := range decode(t, w)["entries"].([]any) {
		if entry := e.(map[string]any); entry["action"] != "noop" {
			t.Errorf("after install: %v", entry)
		}
	}
	reconfigure, _ := json.Marshal(map[string]any{"idempotencyKey": "m2", "inputs": map[string]any{"magento.customers_enabled": true}})
	if w := call(f, "POST", "/api/v1/admin/packs/magento/configure", string(reconfigure), admin); w.Code != 200 {
		t.Fatalf("configure: %d %s", w.Code, w.Body.String())
	}
	if got := scalar(`select enabled::text from pack_domain_control where pack_id = 'magento' and domain = 'customers'`); got != "true" {
		t.Errorf("customers after configure %s", got)
	}
	if got := scalar(`select readiness from pack_action_definition where kind = 'magento.manage_customers'`); got != "ready" {
		t.Errorf("customers action after configure %s", got)
	}
	if got := scalar(`select string_agg(operation_type || '=' || status, ',' order by created_at) from pack_operation`); got != "install=succeeded,configure=succeeded" {
		t.Errorf("operations %s", got)
	}
	if _, err := f.API.changeGraphjin(context.Background(), gjstore.Change{Actor: "admin", Reason: "another source",
		Edit: func(doc []byte) ([]byte, error) {
			var plain map[string]any
			if err := yaml.Unmarshal(doc, &plain); err != nil {
				return nil, err
			}
			plain["tables"] = append(plain["tables"].([]any), map[string]any{"name": "sales_order", "table": "orders", "source": "ledger"})
			return yaml.Marshal(plain)
		}}); err != nil {
		t.Fatal(err)
	}
	taken, _ := json.Marshal(map[string]any{"idempotencyKey": "m3", "inputs": map[string]any{"magento.customers_enabled": false}})
	if w := call(f, "POST", "/api/v1/admin/packs/magento/configure", string(taken), admin); w.Code == 200 ||
		!strings.Contains(w.Body.String(), "DeepORG table sales_order already exists and is not owned by this pack") {
		t.Errorf("a table name of another source: %d %s", w.Code, w.Body.String())
	}
}

func TestMagentoPackApplyRefusesAPIMode(t *testing.T) {
	store, _ := magentoTestStore(t)
	f, _, admin := packCatalogFront(t)
	t.Setenv("HOME", t.TempDir())
	if err := os.WriteFile(filepath.Join(f.API.SecretsDir, "secret-key"), []byte("magento-test-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gj := &fakePackGraphjin{}
	srv := gj.server(t, map[string]any{"name": "other"}, "")
	seed(t, f.API.DB, `insert into data_source (org_id, kind, name, graphql_url, enabled, is_default, auth_mode)
		values ('org', 'graphjin', 'GJ', $1, true, true, 'jwt')`, srv.URL)
	old := packProbeClient
	packProbeClient = magentoTestShop(nil)
	t.Cleanup(func() { packProbeClient = old })
	body, _ := json.Marshal(map[string]any{
		"idempotencyKey": "a1",
		"inputs":         map[string]any{"database.host": store.host, "database.port": store.port, "database.name": store.database, "magento.base_url": store.baseURL},
		"secrets":        map[string]any{"database.analytics_username": store.username, "database.analytics_password": store.password},
	})
	w := call(f, "POST", "/api/v1/admin/packs/magento/install", string(body), admin)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "needs the DeepORG whose config folder OpenNeko manages") {
		t.Fatalf("install: %d %s", w.Code, w.Body.String())
	}
	var status, compensation string
	if err := f.API.DB.QueryRow(context.Background(), `select o.status, o.compensation_status from pack_operation o where o.idempotency_key = 'a1'`).
		Scan(&status, &compensation); err != nil || status != "failed" || compensation != "succeeded" {
		t.Errorf("operation %s %s %v", status, compensation, err)
	}
	if len(gj.take()) != 0 {
		t.Error("DeepORG was changed")
	}
}

func TestMagentoGraphjinUpdateMatchesNode(t *testing.T) {
	abs, err := filepath.Abs(filepath.Join("..", "..", "..", "..", "packs"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENNEKO_PACKS_DIR", abs)
	raw, err := os.ReadFile("testdata/nodemagentoupdate.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Classifications []packs.AttributeClassification
		Updates         []struct {
			Name      string
			Inputs    map[string]any
			Secrets   map[string]string
			Preflight struct {
				DatabaseType, TablePrefix               string
				AvailableAnalyticsTables, BlockedTables []string
			}
			Retired []string
			Update  map[string]any
		}
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	bundle, err := packBundle("org", "magento", "")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fixture.Classifications, bundle.Controls.Classifications) {
		t.Errorf("classifications differ from Node:\n got %v\nwant %v", bundle.Controls.Classifications, fixture.Classifications)
	}
	cases := fixture.Updates
	if len(cases) != 2 {
		t.Fatalf("cases: %d", len(cases))
	}
	for _, c := range cases {
		c.Inputs["magento.table_prefix"] = c.Preflight.TablePrefix
		c.Inputs["database.type"] = c.Preflight.DatabaseType
		inputs, err := resolvePackInputs(bundle, jsValueOf(c.Inputs).(*jsObj))
		if err != nil {
			t.Fatal(err)
		}
		listed := slices.Clone(c.Preflight.BlockedTables)
		for _, name := range c.Preflight.AvailableAnalyticsTables {
			listed = append(listed, c.Preflight.TablePrefix+name)
		}
		got, err := declarativeGraphjinUpdate(bundle, plainJSON(inputs).(map[string]any), c.Secrets, c.Retired, map[string]string{}, nil, "authenticated",
			map[string][]string{"magento_analytics": listed})
		if err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		gotText, _ := packs.CanonicalJSON(plainJSON(jsValueOf(got)))
		wantText, _ := packs.CanonicalJSON(c.Update)
		if gotText != wantText {
			t.Errorf("%s:\n got %s\nwant %s", c.Name, gotText, wantText)
		}
	}
}

func TestMagentoReviewNamesATableThatAnotherSourceReads(t *testing.T) {
	f, _, admin := packCatalogFront(t)
	t.Setenv("HOME", t.TempDir())
	if err := os.WriteFile(filepath.Join(f.API.SecretsDir, "secret-key"), []byte("magento-test-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENNEKO_GRAPHJIN_CONFIG", filepath.Join(t.TempDir(), "prod.yml"))
	storeDocument(t, f.API, "sources: []\ntables: []\n")
	gj := &magentoGraphjin{tables: []catalogRow{{ID: "store.sales_order", DatabaseName: ptr("store"), TableName: ptr("sales_order")}}}
	srv := gj.server(t)
	t.Setenv("OPENNEKO_BUILTIN_GRAPHJIN_URL", srv.URL)
	seed(t, f.API.DB, `insert into data_source (org_id, kind, name, graphql_url, enabled, is_default, auth_mode)
		values ('org', 'graphjin', 'GJ', $1, true, true, 'jwt')`, srv.URL)
	body, _ := json.Marshal(map[string]any{
		"inputs": map[string]any{"database.host": "db.test", "database.port": 3306, "database.name": "magento", "database.type": "mariadb",
			"magento.base_url": "https://shop.test", "magento.store_code": "all"},
		"secrets": map[string]any{"database.analytics_username": "reader", "database.analytics_password": "pw"},
	})
	w := call(f, "POST", "/api/v1/admin/packs/magento/review", string(body), admin)
	if w.Code != 200 {
		t.Fatalf("review: %d %s", w.Code, w.Body.String())
	}
	want := "The data source store already reads tables that this pack needs. " +
		"Remove the data source store in Data settings if nothing else uses it, or ask the publisher of the pack for a version that uses it."
	review := decode(t, w)
	if got := review["tableConflict"]; got != want {
		t.Fatalf("table conflict: %v", got)
	}
	if got := review["tableConflictDetail"]; got != "The data source store reads these tables of the pack: sales_order." {
		t.Fatalf("table conflict detail: %v", got)
	}
	gj.tables = []catalogRow{{ID: "main.customers", DatabaseName: ptr("main"), TableName: ptr("customers")}}
	if w := call(f, "POST", "/api/v1/admin/packs/magento/review", string(body), admin); w.Code != 200 || decode(t, w)["tableConflict"] != nil {
		t.Fatalf("review with no conflict: %d %s", w.Code, w.Body.String())
	}
}
