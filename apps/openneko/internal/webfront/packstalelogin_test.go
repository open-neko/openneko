package webfront

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/open-neko/neko/apps/openneko/internal/gjstore/gjstoretest"
)

const staleLoginDoc = "sources:\n  - name: shop_db\n    kind: database\n    user: shop\n    password: old-secret\ntables: []\n"

func staleLoginEngine(t *testing.T, works string, others []catalogRow) (*API, func() string, string) {
	t.Helper()
	a := &API{SecretsDir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(a.SecretsDir, "secret-key"), []byte("stale-login-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	store := storeDocument(t, a, staleLoginDoc)
	doc := func() string { return gjstoretest.Document(t, store) }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(doc(), "password: "+works) {
			_, _ = w.Write([]byte(`{"errors":[{"message":"Access denied for user 'shop'"}]}`))
			return
		}
		rows := append([]catalogRow{{ID: "shop_db.sales_order", DatabaseName: ptr("shop_db"), TableName: ptr("sales_order")}}, others...)
		out, _ := json.Marshal(map[string]any{"data": map[string]any{"gj_catalog": rows}})
		_, _ = w.Write(out)
	}))
	t.Cleanup(srv.Close)
	return a, doc, srv.URL + "/api/v1/graphql"
}

func newLoginUpdate(password string) packGraphjinUpdate {
	return packGraphjinUpdate{
		update: jsObjOf(
			"update_sources", []any{jsObjOf("name", "shop_db", "kind", "database", "user", "shop", "password", password)},
			"tables", []any{jsObjOf("name", "sales_order", "source", "shop_db", "database", "shop_db")}),
		ownedSources: map[string]bool{"shop_db": true},
		ownedTables:  map[string]bool{"sales_order": true},
	}
}

const newLoginRefused = "OpenNeko cannot connect to the store database with the new login. The old settings stay. Check the user name and password, then try again."

func TestANewLoginIsSavedWhileTheOldLoginKeepsDeepORGDown(t *testing.T) {
	a, doc, endpoint := staleLoginEngine(t, "new-secret", nil)
	ctx := context.Background()
	if _, err := a.packDiscoveredTables(ctx, endpoint, "org"); err == nil {
		t.Fatal("the engine lists its tables with the old login")
	}
	write := func(in packGraphjinUpdate) (*appliedPackGraphjin, error) { return a.applyPackGraphjinConfig(ctx, in) }
	applied, err := a.writePackGraphjin(ctx, endpoint, "org", newLoginUpdate("new-secret"), true, write, newLoginRefused)
	if err != nil || applied == nil {
		t.Fatalf("save the new login: %v", err)
	}
	if got := doc(); !strings.Contains(got, "password: new-secret") || !strings.Contains(got, "name: sales_order") {
		t.Fatalf("stored configuration:\n%s", got)
	}
}

func TestANewLoginThatFailsKeepsTheOldSettings(t *testing.T) {
	a, doc, endpoint := staleLoginEngine(t, "new-secret", nil)
	ctx := context.Background()
	write := func(in packGraphjinUpdate) (*appliedPackGraphjin, error) { return a.applyPackGraphjinConfig(ctx, in) }
	applied, err := a.writePackGraphjin(ctx, endpoint, "org", newLoginUpdate("wrong-secret"), true, write, newLoginRefused)
	if applied != nil || err == nil || err.Error() != newLoginRefused {
		t.Fatalf("a new login that fails: %v", err)
	}
	if got := doc(); got != staleLoginDoc {
		t.Fatalf("the old settings did not stay:\n%s", got)
	}
}

func TestATableOfAnotherSourceFoundAfterTheNewLoginKeepsTheOldSettings(t *testing.T) {
	a, doc, endpoint := staleLoginEngine(t, "new-secret", []catalogRow{{ID: "ledger.sales_order", DatabaseName: ptr("ledger"), TableName: ptr("sales_order")}})
	ctx := context.Background()
	in := newLoginUpdate("new-secret")
	in.ownedTables = map[string]bool{}
	write := func(in packGraphjinUpdate) (*appliedPackGraphjin, error) { return a.applyPackGraphjinConfig(ctx, in) }
	if _, err := a.writePackGraphjin(ctx, endpoint, "org", in, true, write, newLoginRefused); err == nil || !strings.HasPrefix(err.Error(), "The data source ledger already reads the table sales_order.") {
		t.Fatalf("a table of another source: %v", err)
	}
	if got := doc(); got != staleLoginDoc {
		t.Fatalf("the old settings did not stay:\n%s", got)
	}
}
