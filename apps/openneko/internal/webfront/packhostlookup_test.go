package webfront

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"testing"

	"github.com/open-neko/neko/apps/openneko/internal/packs"
)

type fakeHosts map[string]string

func (hosts fakeHosts) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	addr, ok := hosts[host]
	if !ok {
		return nil, errors.New("no such host")
	}
	return []netip.Addr{netip.MustParseAddr("93.184.216.34"), netip.MustParseAddr(addr)}, nil
}

func fakePackHosts(hosts map[string]string) func(context.Context, string, string) ([]netip.Addr, error) {
	return fakeHosts(hosts).LookupNetIP
}

func TestPackSourceHostResolvedAtInstall(t *testing.T) {
	lookup := fakePackHosts(map[string]string{"shop.example.com": "93.184.216.35", "inside.example.com": "10.0.0.5", "meta.example.com": "169.254.169.254"})
	bundle := serviceHealthBundle(t)
	check := func(base string) error {
		return packSourceHostsResolved(context.Background(), lookup, bundle, map[string]any{"service.base_url": base, "service.timezone": "UTC"},
			map[string]string{"service.api_token": "t"}, nil)
	}
	for _, base := range []string{"https://shop.example.com", "http://inside.example.com", "http://unknown.example.com"} {
		if err := check(base); err != nil {
			t.Errorf("%s typed by an admin: %v", base, err)
		}
	}
	if err := check("http://meta.example.com"); err == nil {
		t.Error("a name of a metadata address typed by an admin passed")
	}
	bundle.Manifest.Inputs[0].Default = "https://shop.example.com"
	if err := check("http://inside.example.com"); err == nil || !strings.Contains(err.Error(), "local or private address 10.0.0.5") {
		t.Errorf("a name of a private address from a pack default: %v", err)
	}
	if err := check("https://shop.example.com"); err != nil {
		t.Errorf("a public name: %v", err)
	}
	if err := check("https://unknown.example.com"); err == nil || !strings.Contains(err.Error(), "OpenNeko cannot find the address unknown.example.com") {
		t.Errorf("a name that does not resolve from a pack default: %v", err)
	}
}

func TestPackDatabaseHostChecked(t *testing.T) {
	lookup := fakePackHosts(map[string]string{"db.example.com": "169.254.169.254", "inside.example.com": "10.0.0.5"})
	source := map[string]any{"name": "shop_db", "kind": "database", "type": "postgres", "host": "{{db.host}}", "dbname": "shop", "read_only": true}
	bundle := &packs.Bundle{Manifest: &packs.Manifest{Inputs: []packs.Input{{Key: "db.host", Type: "string"}}},
		Artifacts: []packs.Artifact{{Kind: packs.KindSource, Key: "source.shop_db", Content: source}}}
	resolve := func(host string) error {
		return packSourceHostsResolved(context.Background(), lookup, bundle, map[string]any{"db.host": host}, nil, nil)
	}
	if err := resolve("db.example.com"); err == nil {
		t.Error("a database name of a metadata address passed")
	}
	if err := resolve("inside.example.com"); err != nil {
		t.Errorf("a private database name that an admin typed: %v", err)
	}
	bundle.Manifest.Inputs[0].Default = "db.internal"
	if err := resolve("inside.example.com"); err == nil {
		t.Error("a private database name from a pack default passed")
	}
	for host, allow := range map[string]bool{"169.254.169.254": true, "metadata.google.internal": true, "10.0.0.5": false, "localhost": false} {
		if err := packHostRefused(host, allow); err == nil {
			t.Errorf("the database host %s passed", host)
		}
	}
	if err := packHostRefused("10.0.0.5", true); err != nil {
		t.Errorf("a private host that an admin typed: %v", err)
	}
}

func TestPackSourceHostCheckTakesAnOptionalSecretAsEmpty(t *testing.T) {
	source := map[string]any{"name": "shop_api", "kind": "api", "base_url": "https://shop.example.com", "auth": map[string]any{"type": "bearer", "token": "{{secret.shop.token}}"}}
	bundle := &packs.Bundle{Manifest: &packs.Manifest{Secrets: []packs.Secret{{Key: "shop.token"}}},
		Artifacts: []packs.Artifact{{Kind: packs.KindSource, Key: "source.shop_api", Content: source}}}
	lookup := fakePackHosts(map[string]string{"shop.example.com": "93.184.216.35"})
	if err := packSourceHostsResolved(context.Background(), lookup, bundle, map[string]any{}, nil, nil); err != nil {
		t.Errorf("an install with no optional token: %v", err)
	}
	bundle.Manifest.Secrets[0].Required = true
	if err := packSourceHostsResolved(context.Background(), lookup, bundle, map[string]any{}, nil, nil); err == nil {
		t.Error("an install with no required token passed")
	}
}
