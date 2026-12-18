package webfront

import (
	"context"
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/open-neko/neko/apps/openneko/internal/demoapi"
	"github.com/open-neko/neko/apps/openneko/internal/gjstore"
	"github.com/open-neko/neko/apps/openneko/internal/gjstore/gjstoretest"
	"github.com/open-neko/neko/apps/openneko/internal/testpg"
)

func demoStore(t *testing.T) *gjstore.Store {
	t.Helper()
	seed, err := os.ReadFile("../../../../db/graphjin/dev.sources.example.yml")
	if err != nil {
		t.Fatal(err)
	}
	stored, err := gjstore.Import(seed, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return gjstoretest.New(t, string(stored.Document))
}

func demoOperations() ManagedAPISource {
	return ManagedAPISource{Name: demoapi.SourceName, Spec: demoapi.Spec, BaseURL: "http://demo-api:8080",
		Operations: demoapi.Operations, Roles: []string{"admin", "member", "service"}}
}

func TestRegisterManagedAPISourceOnTheDemoConfig(t *testing.T) {
	ctx := context.Background()
	db := testpg.Migrated(t)
	if _, err := db.Exec(ctx, `insert into organization (id, name) values ('adventureworks', 'AdventureWorks Cycles')`); err != nil {
		t.Fatal(err)
	}
	store := demoStore(t)
	added, err := RegisterManagedAPISource(ctx, db, store, "adventureworks", "openneko seed", demoOperations())
	if err != nil || !added {
		t.Fatalf("register: %v, %v", added, err)
	}
	doc := gjstoretest.Document(t, store)
	root, err := parseGroupGrantsYAML(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := assertDatabaseSourcesReadOnly(root.Content[0]); err != nil {
		t.Fatalf("a database source lost read_only: %v", err)
	}
	operations := configAPIOperations(root.Content[0])
	for _, op := range demoapi.Operations {
		if operations[op].source != demoapi.SourceName {
			t.Fatalf("%s is not a GraphQL field of the operations API: %v", op, operations)
		}
	}
	var config struct {
		Sources []struct {
			Name         string          `yaml:"name"`
			ReadOnly     bool            `yaml:"read_only"`
			Capabilities map[string]bool `yaml:"capabilities"`
			Access       struct {
				Write string `yaml:"write"`
			} `yaml:"access"`
			Specs map[string]struct {
				Operations map[string]struct {
					ExposeMutation bool     `yaml:"expose_mutation"`
					AllowedRoles   []string `yaml:"allowed_roles"`
				} `yaml:"operations"`
			} `yaml:"specs"`
		} `yaml:"sources"`
	}
	if err := yaml.Unmarshal([]byte(doc), &config); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, s := range config.Sources {
		if s.Name != demoapi.SourceName {
			continue
		}
		found = true
		if s.ReadOnly || !s.Capabilities["api.write"] || s.Access.Write != "authenticated" || len(s.Specs) != 1 {
			t.Fatalf("the operations source takes no writes: %+v", s)
		}
		for _, spec := range s.Specs {
			for _, op := range demoapi.Operations {
				o := spec.Operations[op]
				if !o.ExposeMutation || strings.Join(o.AllowedRoles, ",") != "admin,member,service" {
					t.Fatalf("%s: %+v", op, o)
				}
			}
		}
	}
	if !found {
		t.Fatalf("no operations source in:\n%s", doc)
	}

	plan, err := planGraphjinAPIMutation([]byte(doc), store.Dir,
		`mutation { place_purchase_order(call: {body: {vendor_id: 1496, items: [{product_id: 707, quantity: 500}]}}) { ok } }`, nil)
	if err != nil || plan == nil {
		t.Fatalf("plan: %+v, %v", plan, err)
	}
	if plan.source != "operations" || plan.method != "POST" || plan.path != "/purchase-orders" || plan.title != "Place a purchase order" ||
		plan.labels["vendor_id"] != "Vendor" || plan.labels["unit_price"] != "Unit price" {
		t.Fatalf("plan = %+v", plan)
	}

	var status, base string
	if err := db.QueryRow(ctx, `select status, base_url from openapi_spec_asset where org_id = 'adventureworks' and source_name = 'operations'`).Scan(&status, &base); err != nil {
		t.Fatal(err)
	}
	if status != "active" || base != "http://demo-api:8080" {
		t.Fatalf("the document is %s at %s", status, base)
	}

	again, err := RegisterManagedAPISource(ctx, db, store, "adventureworks", "openneko seed", demoOperations())
	if err != nil || again || gjstoretest.Document(t, store) != doc {
		t.Fatalf("a second run changed the config: %v, %v", again, err)
	}
}

func TestRegisterManagedAPISourceKeepsAnotherSource(t *testing.T) {
	ctx := context.Background()
	db := testpg.Migrated(t)
	if _, err := db.Exec(ctx, `insert into organization (id, name) values ('o1', 'O')`); err != nil {
		t.Fatal(err)
	}
	store := demoStore(t)
	src := demoOperations()
	src.Name = "adventureworks"
	if _, err := RegisterManagedAPISource(ctx, db, store, "o1", "openneko seed", src); err == nil || !strings.Contains(err.Error(), "exists already") {
		t.Fatalf("the database source was replaced: %v", err)
	}
}
