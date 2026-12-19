package webfront

import (
	"context"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDiagnosisReportHoldsNoSecret(t *testing.T) {
	t.Setenv("OPENNEKO_SERVE_SOCKET", "")
	t.Setenv("OPENNEKO_SERVE_URL", "")
	t.Setenv("NEKO_EMBEDDING_URL", "")
	t.Setenv("OPENNEKO_SANDBOX_URL", "")
	f, _, db := signinFront(t, liveScalekit)
	f.API.Version = "7.3.2"
	var mu sync.Mutex
	var dialed []string
	old := diagnosisDial
	diagnosisDial = func(_ context.Context, address string) error {
		mu.Lock()
		defer mu.Unlock()
		dialed = append(dialed, address)
		return nil
	}
	t.Cleanup(func() { diagnosisDial = old })

	seed(t, db, `insert into app_user (id, org_id, email, name) values ('u2', 'org', 'jane.doe@acme-fake.example', 'Jane Rivera')`)
	seed(t, db, `insert into data_source (org_id, kind, name, graphql_url, enabled, is_default) values
		('org', 'graphjin', 'main', 'https://svc:s3cr3t-db-pass@erp.acme-fake.example/api/v1/graphql', true, true)`)
	seed(t, db, `insert into pack_install (org_id, pack_id, version, status, manifest_hash, config, last_error) values
		('org', 'acme-erp-sync', '1.2.0', 'failed', 'h', '{}',
		 'login to erp.acme-fake.example as jane.doe@acme-fake.example failed: password=hunter2-fake-pass, order "refund 5512 for my aunt"')`)
	seed(t, db, `insert into llm_provider_config (org_id, scope, provider, model, enabled, config, secrets) values
		('org', 'primary', 'ollama', 'llama3.2', true, '{"url":"http://ollama.acme-fake.internal:11434"}', '{"apiKey":"sk-proj-FAKEfakeFAKEfake1234567890"}'),
		('org', 'research', 'anthropic', 'claude-x', true, '{}', '{"apiKey":"sk-ant-FAKEfakeFAKEfake123456"}')`)

	w := call(f, "POST", "/api/v1/admin/diagnosis", "", sessionCookie("admin"))
	if w.Code != 200 {
		t.Fatalf("diagnosis %d %s", w.Code, w.Body.String())
	}
	got := decode(t, w)
	text, _ := got["report"].(string)
	if !strings.HasPrefix(got["fileName"].(string), "openneko-diagnosis-") {
		t.Errorf("file name %v", got["fileName"])
	}
	for _, bad := range []string{"s3cr3t-db-pass", "hunter2-fake-pass", "sk-proj-", "sk-ant-", "jane.doe", "acme-fake", "Jane", "Rivera",
		"5512", "aunt", "svc:", "acme-erp-sync", "a@example.com", "Ada"} {
		if strings.Contains(text, bad) {
			t.Errorf("the report holds %q:\n%s", bad, text)
		}
	}
	for _, want := range []string{"version: 7.3.2", "database: answers", "provider: ollama (on)",
		"provider reachable: ollama: reachable", "provider: anthropic (on)", "active users: 3", "data: DeepORG reachable, at [connection address]", "order [text]", "password=[hidden]", "as [email] failed"} {
		if !strings.Contains(text, want) {
			t.Errorf("the report lacks %q:\n%s", want, text)
		}
	}
	if !regexp.MustCompile(`pack: uploaded pack host-[0-9a-f]{6} 1\.2\.0: failed`).MatchString(text) {
		t.Errorf("an uploaded pack must show as a code:\n%s", text)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(dialed) == 0 {
		t.Error("the providers were not probed")
	}
}

func TestDiagnosisSocketSharesTheSalt(t *testing.T) {
	f, _, db := signinFront(t, liveScalekit)
	seed(t, db, `insert into pack_install (org_id, pack_id, version, status, manifest_hash, config, last_error) values
		('org', 'acme-erp-sync', '1', 'failed', 'h', '{}', 'erp.acme-fake.example refused')`)
	salt := []byte("0123456789abcdef")
	a := f.API.Diagnosis(context.Background(), "org", salt, time.Now())
	b := f.API.Diagnosis(context.Background(), "org", salt, time.Now())
	code := regexp.MustCompile(`host-[0-9a-f]{6} refused`)
	if ca, cb := code.FindString(a.Text()), code.FindString(b.Text()); ca == "" || ca != cb {
		t.Fatalf("one salt must give one code: %q %q", ca, cb)
	}
}
