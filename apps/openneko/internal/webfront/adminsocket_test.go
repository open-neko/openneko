package webfront

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOperatorHandlerServesPackRoutes(t *testing.T) {
	f, _, _ := packCatalogFront(t)
	h := f.API.OperatorHandler()
	do := func(method, path, contentType, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if contentType != "" {
			r.Header.Set("Content-Type", contentType)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := do("GET", "/admin/packs", "", ""); w.Code != 200 || len(decode(t, w)["packs"].([]any)) == 0 {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	if w := do("GET", "/admin/packs/magento/inspect?version=", "", ""); w.Code != 200 || decode(t, w)["manifest"] == nil {
		t.Fatalf("inspect: %d %s", w.Code, w.Body.String())
	}
	w := do("POST", "/admin/packs/upload", "application/zip", servicePackZip(t, nil))
	if got := decode(t, w); w.Code != 200 || got["packId"] != "service-health" || got["uploadedBy"] != nil {
		t.Fatalf("upload: %d %s", w.Code, w.Body.String())
	}
	if w := do("GET", "/admin/packs/magento/status", "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("status of a pack not installed: %d %s", w.Code, w.Body.String())
	}
	if w := do("POST", "/admin/packs/magento/explode", "application/json", "{}"); w.Code != http.StatusNotFound {
		t.Fatalf("unknown action: %d", w.Code)
	}
	if w := do("POST", "/admin/sources/check", "application/json", `{"type":"snowflake","host":"h","dbname":"d","user":"u"}`); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"supported":false`) {
		t.Fatalf("source check on socket: %d %s", w.Code, w.Body.String())
	}
	if w := do("POST", "/admin/graphjin/import", "application/json", `{"update_sources":[]}`); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "has no GraphJin store") {
		t.Fatalf("graphjin import without a store: %d %s", w.Code, w.Body.String())
	}
	if w := do("GET", "/admin/graphjin/document", "", ""); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("document without a store: %d %s", w.Code, w.Body.String())
	}
	store := storeDocument(t, f.API, "sources: []\n")
	if w := do("GET", "/admin/graphjin/document", "", ""); w.Code != http.StatusOK || decode(t, w)["document"] != "sources: []\n" {
		t.Fatalf("document: %d %s", w.Code, w.Body.String())
	}
	if w := do("PUT", "/admin/graphjin/document", "application/json", `{"document":"sources: []\nblocklist:\n  - secret\n","reason":"hide a table"}`); w.Code != http.StatusOK || decode(t, w)["changed"] != true {
		t.Fatalf("put: %d %s", w.Code, w.Body.String())
	}
	if history, err := store.History(t.Context(), 5); err != nil || history[0].Actor != "operator" || history[0].Reason != "hide a table" {
		t.Fatalf("history after put: %+v %v", history, err)
	}
	if w := do("PUT", "/admin/graphjin/document", "application/json", `{"document":" "}`); w.Code != http.StatusBadRequest {
		t.Fatalf("empty document: %d %s", w.Code, w.Body.String())
	}
	if w := do("GET", "/api/v1/admin/settings", "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("the socket serves only the operator routes: %d", w.Code)
	}
}
