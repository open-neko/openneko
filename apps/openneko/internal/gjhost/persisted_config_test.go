package gjhost

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestPinnedLoaderReadsTheConfigTheApprovalWorkerWrites(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "packages", "llm", "test", "fixtures", "graphjin-persisted-config.yml"))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := StoredDocument(raw)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := loadStored(string(doc), testJWTSecret, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var role *string
	for _, r := range loaded.Roles {
		if r.Name == "support" {
			role = &r.Match
		}
	}
	if role == nil || *role != "role = 'support'" {
		t.Fatalf("role support = %v", role)
	}
	var found bool
	for _, s := range loaded.Sources {
		if s.Name != "shop" {
			continue
		}
		found = true
		if s.Type != "mysql" || !s.ReadOnly || s.Port != 3306 {
			t.Fatalf("shop source = %+v", s)
		}
		if !slices.Equal(s.Access.BlockedTables, []string{"admin_user", "oauth_token"}) ||
			!slices.Equal(s.Access.AdminTables, []string{"sales_invoice"}) {
			t.Fatalf("shop access = %+v", s.Access)
		}
	}
	if !found {
		t.Fatal("source shop is missing")
	}
}
