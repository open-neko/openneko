package webfront

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/open-neko/neko/apps/openneko/internal/gjstore"
)

func TestAdminGraphjinConfig(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "agentic.yml")
	t.Setenv("OPENNEKO_GRAPHJIN_CONFIG", file)
	f, _, _ := signinFront(t, liveScalekit)
	if err := os.WriteFile(filepath.Join(f.API.SecretsDir, "secret-key"), []byte("graphjin-test-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	const path = "/api/v1/admin/graphjin/config"
	if w := call(f, "GET", path, "", sessionCookie("member")); w.Code != 403 {
		t.Fatalf("member: %d %s", w.Code, w.Body.String())
	}
	if w := call(f, "GET", path, "", nil); w.Code == 200 {
		t.Fatalf("anonymous: %d", w.Code)
	}
	type view struct {
		Descriptions []graphjinDescription `json:"descriptions"`
		File         graphjinFileView      `json:"file"`
	}
	read := func() (view, string) {
		t.Helper()
		w := call(f, "GET", path, "", sessionCookie("admin"))
		var v view
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil {
			t.Fatalf("admin: %d %s", w.Code, w.Body.String())
		}
		return v, w.Body.String()
	}
	if v, _ := read(); len(v.Descriptions) != 0 || v.File.Error == nil || *v.File.Error != "this OpenNeko has no GraphJin store" || v.File.State != nil {
		t.Errorf("no store: %+v", v)
	}
	store := storeDocument(t, f.API, "")
	if v, _ := read(); v.File.Error == nil || *v.File.Error != "the store holds no configuration" || v.File.Version != nil {
		t.Errorf("empty store: %+v", v.File)
	}
	const pass = "s3cr3t-planted"
	stored, err := store.Apply(t.Context(), gjstore.Change{Actor: "test", Reason: "first", Edit: func([]byte) ([]byte, error) {
		return []byte("# password: " + pass + "\ndatabase:\n  host: db\n  password: " + pass + "\nurl: postgres://u:" + pass + "@h/x\n" +
			"sources:\n  - name: erp\n    kind: database\n    type: postgres\n    dbname: erp\n    password: " + pass + "\n"), nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, graphjinStateFile), []byte(`{"state":"restarting","reason":"dial postgres://u:`+pass+`@h failed","restarts":2}`), 0o600); err != nil {
		t.Fatal(err)
	}

	v, raw := read()
	if strings.Contains(raw, pass) {
		t.Fatalf("view holds the secret: %s", raw)
	}
	if v.File.YAML == nil || !strings.Contains(*v.File.YAML, `password: "[REDACTED]"`) || strings.Contains(*v.File.YAML, "#") ||
		v.File.Version == nil || *v.File.Version != stored.Version {
		t.Errorf("file: %+v", v.File)
	}
	if s := v.File.State; s == nil || s.State != "restarting" || s.Restarts != 2 || s.Reason == nil || !strings.Contains(*s.Reason, "[REDACTED]@h") {
		t.Errorf("state: %+v", v.File.State)
	}
	if len(v.Descriptions) != 1 || v.Descriptions[0].Source["name"] != "Stored config" || v.Descriptions[0].Error != nil {
		t.Fatalf("descriptions: %s", raw)
	}
	if !strings.Contains(raw, `"summary":{"sources":[{"name":"erp","kind":"database","sentences":["A PostgreSQL source: database erp`) {
		t.Errorf("summary: %s", raw)
	}
}
