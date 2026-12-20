package webfront

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	_, err := a.writePackGraphjin(ctx, endpoint, "org", in, true, write, newLoginRefused)
	var conflict *tableConflictError
	if !errors.As(err, &conflict) || !strings.HasPrefix(err.Error(), "The data source ledger already reads tables that this pack needs.") ||
		conflict.detail() != "The data source ledger reads these tables of the pack: sales_order." {
		t.Fatalf("a table of another source: %v", err)
	}
	if got := doc(); got != staleLoginDoc {
		t.Fatalf("the old settings did not stay:\n%s", got)
	}
}

func TestAFailedLoadOfANewLoginNamesWhatStays(t *testing.T) {
	for _, c := range []struct {
		name  string
		loads func(calls int) error
		down  bool
		want  string
	}{
		{"the old settings load again", func(calls int) error {
			if calls == 1 {
				return errors.New("source shop_db did not connect")
			}
			return nil
		}, false, newLoginRefused},
		{"the old settings do not load again", func(int) error { return errors.New("source shop_db did not connect") }, false, packLoginNotPutBack},
		{"DeepORG does not answer", func(int) error { return errors.New("timed out") }, true, packGraphjinDown},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := &API{SecretsDir: t.TempDir()}
			if err := os.WriteFile(filepath.Join(a.SecretsDir, "secret-key"), []byte("stale-login-key\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			store := storeDocument(t, a, staleLoginDoc)
			calls := 0
			store.Reloaded = func(context.Context, string, time.Time) error {
				calls++
				return c.loads(calls)
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				if !c.down && strings.Contains(string(raw), "PackSourceAnswers") {
					_, _ = w.Write([]byte(`{"data":{"gj_config":{"serv":{}}}}`))
					return
				}
				_, _ = w.Write([]byte(`{"errors":[{"message":"Access denied for user 'shop'"}]}`))
			}))
			t.Cleanup(srv.Close)
			ctx := context.Background()
			write := func(in packGraphjinUpdate) (*appliedPackGraphjin, error) { return a.applyPackGraphjinConfig(ctx, in) }
			_, err := a.writePackGraphjin(ctx, srv.URL+"/api/v1/graphql", "org", newLoginUpdate("new-secret"), true, write, newLoginRefused)
			if err == nil || err.Error() != c.want {
				t.Fatalf("got %v, want %q", err, c.want)
			}
		})
	}
}

func TestATableConflictPutsTheTableNamesInTheDetails(t *testing.T) {
	discovered := []any{jsObjOf("name", "sales_order", "source", "store"), jsObjOf("name", "sales_order_item", "source", "store")}
	requested := []any{jsObjOf("name", "sales_order", "source", "shop"), jsObjOf("name", "sales_order_item", "source", "shop")}
	err := assertPackShadowsNoTable(requested, discovered, map[string]bool{}, map[string]bool{})
	w := httptest.NewRecorder()
	sendPackFailure(w, 409, fmt.Errorf("apply: %w", err), "install")
	var body struct {
		Error      string `json:"error"`
		Diagnostic struct {
			Causes []string `json:"causes"`
		} `json:"diagnostic"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(body.Error, "sales_order") || !strings.Contains(body.Error, "The data source store already reads tables that this pack needs.") {
		t.Fatalf("error: %s", body.Error)
	}
	if len(body.Diagnostic.Causes) != 2 || body.Diagnostic.Causes[1] != "The data source store reads these tables of the pack: sales_order, sales_order_item." {
		t.Fatalf("causes: %q", body.Diagnostic.Causes)
	}
}
