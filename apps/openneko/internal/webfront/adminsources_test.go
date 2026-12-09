package webfront

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/open-neko/neko/apps/openneko/internal/gjstore"
	"github.com/open-neko/neko/apps/openneko/internal/gjstore/gjstoretest"
)

func TestAdminGraphjinSourcesTablesAndHistory(t *testing.T) {
	seedDoc, err := os.ReadFile("../../../../db/graphjin/customer.sources.example.yml")
	if err != nil {
		t.Fatal(err)
	}
	stored, err := gjstore.Import(seedDoc, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f, _, _ := signinFront(t, liveScalekit)
	store := gjstoretest.New(t, string(stored.Document))
	f.API.GJ = store
	admin, member := sessionCookie("admin"), sessionCookie("member")
	const sources, history = "/api/v1/admin/graphjin/sources", "/api/v1/admin/graphjin/history"
	const pass = "s3cr3t-planted-pass"

	for _, path := range []string{sources, history, "/api/v1/admin/graphjin/tables?source=erp"} {
		if w := call(f, "GET", path, "", member); w.Code != 403 {
			t.Fatalf("member GET %s: %d %s", path, w.Code, w.Body.String())
		}
	}
	if w := call(f, "POST", sources, `{"action":"remove_source","name":"erp"}`, member); w.Code != 403 {
		t.Fatalf("member POST: %d %s", w.Code, w.Body.String())
	}

	if w := call(f, "PUT", "/api/v1/settings/source-secrets",
		`{"name":"ERP_PASSWORD","value":"`+pass+`","host":"db.internal","port":"5432","dbname":"erp","user":"reader"}`, admin); w.Code != 200 {
		t.Fatalf("secret: %d %s", w.Code, w.Body.String())
	}
	register := `{"action":"register_source","kind":"database","name":"erp","type":"postgres","host":"db.internal","port":5432,"dbname":"erp","user":"reader","secretRef":"ERP_PASSWORD"`
	w := call(f, "POST", sources, register+`}`, admin)
	if w.Code != 200 {
		t.Fatalf("register: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), pass) {
		t.Fatalf("the answer holds the password: %s", w.Body.String())
	}
	doc := gjstoretest.Document(t, store)
	if !strings.Contains(doc, pass) || !strings.Contains(doc, "read_only: true") {
		t.Fatalf("stored document:\n%s", doc)
	}
	if w := call(f, "POST", sources, register+`}`, admin); w.Code != 400 || !strings.Contains(w.Body.String(), "already exists") {
		t.Fatalf("second register: %d %s", w.Code, w.Body.String())
	}
	if w := call(f, "POST", sources, register+`,"replace":true}`, admin); w.Code != 200 {
		t.Fatalf("replace: %d %s", w.Code, w.Body.String())
	}
	if w := call(f, "POST", sources, `{"action":"register_source","kind":"database","name":"bad","type":"postgres","host":"db.internal","dbname":"erp","user":"reader","secretRef":"NOT_SAVED"}`, admin); w.Code != 400 {
		t.Fatalf("unknown secret: %d %s", w.Code, w.Body.String())
	}

	w = call(f, "GET", sources, "", admin)
	var list struct {
		Sources []struct {
			Name     string `json:"name"`
			Kind     string `json:"kind"`
			ReadOnly bool   `json:"readOnly"`
		} `json:"sources"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &list) != nil || strings.Contains(w.Body.String(), pass) {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	if len(list.Sources) != 1 || list.Sources[0].Name != "erp" || list.Sources[0].Kind != "database" || !list.Sources[0].ReadOnly {
		t.Fatalf("list: %s", w.Body.String())
	}

	tables := func(body string) {
		t.Helper()
		if w := call(f, "POST", sources, body, admin); w.Code != 200 {
			t.Fatalf("tables %s: %d %s", body, w.Code, w.Body.String())
		}
	}
	tables(`{"action":"set_source_tables","source":"erp","blockedTables":["public.payroll"],"adminTables":["public.invoices"]}`)
	tables(`{"action":"set_source_tables","source":"erp","adminTables":["public.payroll"],"openTables":["public.invoices"]}`)
	doc = gjstoretest.Document(t, store)
	if strings.Contains(doc, "invoices") || strings.Count(doc, "public.payroll") != 1 {
		t.Fatalf("a moved table is in two lists, or an open table is still listed:\n%s", doc)
	}

	w = call(f, "GET", history, "", admin)
	var hist struct {
		Versions []struct {
			ID     string `json:"id"`
			Reason string `json:"reason"`
		} `json:"versions"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &hist) != nil || len(hist.Versions) < 4 {
		t.Fatalf("history: %d %s", w.Code, w.Body.String())
	}
	registered := hist.Versions[len(hist.Versions)-2]
	w = call(f, "GET", history+"/"+registered.ID, "", admin)
	var detail struct {
		Before, After  string
		SecretsChanged bool `json:"secretsChanged"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &detail) != nil || strings.Contains(w.Body.String(), pass) {
		t.Fatalf("version: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(detail.After, "erp") || strings.Contains(detail.Before, "db.internal") || detail.SecretsChanged {
		t.Fatalf("version: %s", w.Body.String())
	}

	if w := call(f, "POST", sources, `{"action":"remove_source","name":"erp"}`, admin); w.Code != 200 {
		t.Fatalf("remove: %d %s", w.Code, w.Body.String())
	}
	if doc := gjstoretest.Document(t, store); strings.Contains(doc, "db.internal") {
		t.Fatalf("the source is still stored:\n%s", doc)
	}
	if w := call(f, "POST", history+"/"+registered.ID+"/restore", "{}", admin); w.Code != 200 {
		t.Fatalf("restore: %d %s", w.Code, w.Body.String())
	}
	if doc := gjstoretest.Document(t, store); !strings.Contains(doc, "db.internal") || !strings.Contains(doc, pass) {
		t.Fatalf("restore did not bring the source back:\n%s", doc)
	}
	if w := call(f, "POST", history+"/not-a-version/restore", "{}", admin); w.Code < 400 || w.Code >= 500 {
		t.Fatalf("bad version id: %d %s", w.Code, w.Body.String())
	}
}
