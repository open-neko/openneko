package webfront

import (
	"context"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/open-neko/neko/apps/openneko/internal/gjstore"
	"github.com/open-neko/neko/apps/openneko/internal/gjstore/gjstoretest"
)

func TestApplyPackGraphjinConfigToTheStore(t *testing.T) {
	original := "sources:\n  - name: slack\n    kind: api\n    read_only: false\ntables:\n  - name: kept\n    source: slack\n"
	a := &API{}
	store := storeDocument(t, a, original)
	ctx := context.Background()
	update := jsObjOf(
		"source_patches", []any{jsObjOf("name", "slack", "read_only", true, "access", jsObjOf("read", "blocked", "write", "blocked", "delete", "blocked"))},
		"tables", []any{jsObjOf("name", "added", "source", "slack", "database", "slack")})
	applied, err := a.applyPackGraphjinConfig(ctx, packGraphjinUpdate{update: update, ownedSources: map[string]bool{"slack": true}, actor: "admin", reason: "install the Slack pack"})
	if err != nil {
		t.Fatal(err)
	}
	doc, version, err := store.Read(ctx)
	if err != nil || applied.catalogRevision != version {
		t.Fatalf("revision %v, store version %v: %v", applied.catalogRevision, version, err)
	}
	var written struct {
		Sources []map[string]any
		Tables  []map[string]any
	}
	if err := yaml.Unmarshal(doc, &written); err != nil {
		t.Fatal(err)
	}
	access, _ := written.Sources[0]["access"].(map[string]any)
	if written.Sources[0]["read_only"] != true || access["read"] != "blocked" || access["delete"] != "blocked" {
		t.Errorf("source %v", written.Sources)
	}
	if len(written.Tables) != 2 || written.Tables[1]["name"] != "added" || written.Tables[1]["database"] != nil {
		t.Errorf("tables %v", written.Tables)
	}
	history, err := store.History(ctx, 10)
	if err != nil || len(history) != 2 || history[0].Actor != "admin" || history[0].Reason != "install the Slack pack" {
		t.Fatalf("history %+v: %v", history, err)
	}

	// The same update again writes a version, because a pack can change
	// the files beside the document.
	if _, err := a.applyPackGraphjinConfig(ctx, packGraphjinUpdate{update: update, ownedSources: map[string]bool{"slack": true}}); err != nil {
		t.Fatal(err)
	}
	if _, again, _ := store.Read(ctx); again == version {
		t.Error("the same pack update did not write a version")
	}

	if err := applied.restore(ctx); err != nil {
		t.Fatal(err)
	}
	if got := gjstoretest.Document(t, store); got != original {
		t.Errorf("restore:\n%s", got)
	}
	if _, err := a.changeGraphjin(ctx, gjstore.Change{Actor: "admin", Reason: "a newer change",
		Edit: func(doc []byte) ([]byte, error) { return append(doc, []byte("blocklist:\n  - secrets\n")...), nil }}); err != nil {
		t.Fatal(err)
	}
	if err := applied.restore(ctx); err == nil || !strings.Contains(err.Error(), "the newer state is kept") {
		t.Errorf("restore over a newer change: %v", err)
	}
}

func TestApplyPackGraphjinConfigOwnership(t *testing.T) {
	a := &API{}
	const original = "sources:\n  - name: shop\n    kind: database\ntables:\n  - name: orders\n"
	store := storeDocument(t, a, original)
	for _, c := range []struct {
		in   packGraphjinUpdate
		want string
	}{
		{packGraphjinUpdate{update: jsObjOf("update_sources", []any{jsObjOf("name", "shop")})}, "DeepORG source shop already exists and is not owned by this pack"},
		{packGraphjinUpdate{update: jsObjOf("tables", []any{jsObjOf("name", "orders")}), ownedTables: map[string]bool{}}, "DeepORG table orders already exists and is not owned by this pack"},
		{packGraphjinUpdate{update: jsObjOf("tables", []any{jsObjOf("name", "orders", "source", "store")}), ownedTables: map[string]bool{},
			ownedSources: map[string]bool{"store": true}}, "DeepORG table orders already exists and is not owned by this pack"},
	} {
		if _, err := a.applyPackGraphjinConfig(context.Background(), c.in); err == nil || err.Error() != c.want {
			t.Errorf("got %v, want %s", err, c.want)
		}
	}
	if got := gjstoretest.Document(t, store); got != original {
		t.Errorf("a refused update changed the document:\n%s", got)
	}
	storeDocument(t, a, "sources:\n  - name: store\n    kind: database\ntables:\n  - name: orders\n    source: store\n")
	if _, err := a.applyPackGraphjinConfig(context.Background(), packGraphjinUpdate{update: jsObjOf("tables", []any{jsObjOf("name", "orders", "source", "store")}),
		ownedTables: map[string]bool{}, ownedSources: map[string]bool{"store": true}}); err != nil {
		t.Errorf("a table of an owned source: %v", err)
	}
	if err := unsupportedGraphjinConfigAPI([]string{`Cannot query field "preview_id" on type`}); err == nil || !strings.Contains(err.Error(), "needs DeepORG 3.18.35 or later") {
		t.Errorf("old DeepORG: %v", err)
	}
}
