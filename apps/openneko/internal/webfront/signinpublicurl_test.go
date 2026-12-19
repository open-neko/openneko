package webfront

import (
	"os"
	"strings"
	"testing"

	"github.com/open-neko/neko/apps/openneko/internal/secrets"
	"github.com/open-neko/neko/apps/openneko/internal/testpg"
)

func TestPublicURLReadErrorKeepsSignInOn(t *testing.T) {
	t.Setenv("OPENNEKO_PUBLIC_URL", "")
	db := testpg.Migrated(t)
	seedOrg(t, db)
	seed(t, db, `insert into llm_provider_config (org_id, scope, provider, model, config) values ('org', 'public-url', 'none', '', '{"url":"https://neko.example"}')`)
	g := newGate(t)
	g.DB = db
	seedSignInSecrets(t, g.SecretsDir, `{"provider":{"pluginName":"magic-link"}}`)
	if s := g.Status(t.Context()); !s.Live() {
		t.Fatalf("email-link sign-in with a saved public URL: %+v", s)
	}
	seed(t, db, `alter table llm_provider_config rename to llm_provider_config_gone`)
	g.Reset()
	g.marker = nil
	s := g.Status(t.Context())
	if !s.Live() || s.Pending != nil {
		t.Fatalf("a failed read of the public URL changed sign-in: %+v", s)
	}
	raw, err := os.ReadFile(g.MarkerPath)
	if err != nil || !strings.Contains(string(raw), "magic-link") {
		t.Fatalf("the marker after a failed read: %s %v", raw, err)
	}
}

func TestSettingsClearedOnPurposeTurnSignInOff(t *testing.T) {
	db := testpg.Migrated(t)
	seedOrg(t, db)
	seed(t, db, `update app_user set last_login_at = now() where id = 'admin'`)
	g := newGate(t)
	g.DB = db
	if s := g.Status(t.Context()); !s.Unknown {
		t.Fatalf("empty settings after a sign-in: %+v", s)
	}
	if err := secrets.Write(secrets.Store{"signin": {"CLEARED_AT": "2026-12-20T00:00:00Z"}}, g.SecretsDir); err != nil {
		t.Fatal(err)
	}
	g.Reset()
	if s := g.Status(t.Context()); s.Unknown || s.Live() {
		t.Fatalf("settings cleared on purpose: %+v", s)
	}
}
