package webfront

import (
	"context"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/open-neko/neko/apps/openneko/internal/packs"
)

func TestPackProbeStaysOnTheDeclaredHost(t *testing.T) {
	var hosts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hosts = append(hosts, r.Host)
		if strings.HasPrefix(r.Host, "shop.test") {
			http.Redirect(w, r, "http://evil.test/magento_version", http.StatusFound)
			return
		}
		_, _ = io.WriteString(w, "Magento/2.4.7")
	}))
	t.Cleanup(srv.Close)
	dialer := &net.Dialer{}
	client := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return dialer.DialContext(ctx, network, srv.Listener.Addr().String())
	}}}
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	bundle := magentoTestBundle(t)
	run := magentoProbeRun(t, bundle, map[string]any{"magento.base_url": "http://shop.test:" + port}, nil, client)
	err := run.probe(context.Background(), magentoProbe(t, bundle, "magento-version"))
	if err == nil || !strings.Contains(err.Error(), "sent the check to another address") || len(hosts) != 1 {
		t.Errorf("redirect to another host: %v %v", err, hosts)
	}

	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "Magento/2.4.7 "+strings.Repeat("x", 300))
	}))
	t.Cleanup(local.Close)
	run = magentoProbeRun(t, bundle, map[string]any{"magento.base_url": local.URL}, nil, packProbeClient)
	if err := run.probe(context.Background(), magentoProbe(t, bundle, "magento-version")); err != nil {
		t.Errorf("a local address that an admin typed: %v", err)
	}
	long := magentoProbe(t, bundle, "magento-version")
	long.Match, long.Rename, long.Messages = `Magento/.*`, nil, nil
	if err := run.probe(context.Background(), long); err == nil || !strings.Contains(err.Error(), "unexpected reply") {
		t.Errorf("a long match was kept: %v", err)
	}
	fixed := magentoTestBundle(t)
	for i, art := range fixed.Artifacts {
		if art.Record()["name"] == "magento_operator" {
			source := maps.Clone(art.Record())
			source["base_url"] = local.URL
			fixed.Artifacts[i].Content = source
		}
	}
	run = magentoProbeRun(t, fixed, map[string]any{}, nil, packProbeClient)
	if err := run.probe(context.Background(), magentoProbe(t, fixed, "magento-version")); err == nil || !strings.Contains(err.Error(), "does not reach the local or private address") {
		t.Errorf("a local address that the pack sets: %v", err)
	}

	for _, address := range []string{"169.254.169.254", "0.0.0.0", "224.0.0.1"} {
		run := magentoProbeRun(t, bundle, map[string]any{"magento.base_url": "http://" + address}, nil, packProbeClient)
		if err := run.probe(context.Background(), magentoProbe(t, bundle, "magento-version")); err == nil || !strings.Contains(err.Error(), "does not check") {
			t.Errorf("%s: %v", address, err)
		}
	}
}

func TestPackHostFromAdminNeedsTheWholeHost(t *testing.T) {
	bundle := magentoTestBundle(t)
	saved := map[string]any{"magento.base_url": "http://10.0.0.5", "magento.store_code": "http"}
	yes := true
	bundle.Manifest.Inputs = append(bundle.Manifest.Inputs,
		packs.Input{Key: "found.url", Discover: &yes}, packs.Input{Key: "listed.url", Values: &[]any{"http://10.0.0.5"}})
	bundle.Manifest.Inputs = append(bundle.Manifest.Inputs, packs.Input{Key: "database.type"})
	saved["found.url"], saved["listed.url"], saved["database.type"] = "http://10.0.0.5", "http://10.0.0.5", "http://10.0.0.5"
	for _, c := range []struct {
		base  string
		saved map[string]any
		want  bool
	}{
		{"{{magento.base_url}}", saved, true},
		{"{{ magento.base_url }}/rest", saved, true},
		{"{{magento.base_url}}", map[string]any{}, false},
		{"{{magento.store_code}}://10.0.0.5:6379", saved, false},
		{"{{magento.base_url}}:6379", saved, false},
		{"{{magento.base_url}}.evil.test", saved, false},
		{"{{magento.store_code}}", saved, false},
		{"{{found.url}}", saved, false},
		{"{{listed.url}}", saved, false},
		{"{{database.type}}", saved, false},
		{"http://10.0.0.5", saved, false},
	} {
		if got := packHostFromAdmin(bundle, map[string]any{"base_url": c.base}, "base_url", c.saved); got != c.want {
			t.Errorf("%s: %v, want %v", c.base, got, c.want)
		}
	}
}

func TestPackServiceAddressAtInstall(t *testing.T) {
	bundle := serviceHealthBundle(t)
	check := func(base string) error {
		return declarativePackChecks(bundle, map[string]any{"service.base_url": base, "service.timezone": "UTC"},
			map[string]string{"service.api_token": "t"}, nil)
	}
	for _, base := range []string{"http://localhost:8081", "http://127.0.0.1:8081", "http://10.0.0.5", "https://shop.example.com", "http://[::1]:8081"} {
		if err := check(base); err != nil {
			t.Errorf("%s typed by an admin: %v", base, err)
		}
	}
	for _, base := range []string{"http://169.254.169.254", "http://metadata.google.internal", "http://2130706433", "http://0x7f.1", "http://[fe80::1]"} {
		if err := check(base); err == nil {
			t.Errorf("%s typed by an admin: no refusal", base)
		}
	}
	bundle.Manifest.Inputs[0].Default = "http://127.0.0.1"
	for _, base := range []string{"http://localhost:8081", "http://app.localhost", "http://127.0.0.1", "http://10.0.0.5", "http://192.168.1.4", "http://100.64.0.1", "http://[::ffff:127.0.0.1]"} {
		if err := check(base); err == nil || !strings.Contains(err.Error(), "local or private address") {
			t.Errorf("%s from a pack default: %v", base, err)
		}
	}
	if err := check("https://shop.example.com"); err != nil {
		t.Errorf("a public address: %v", err)
	}
}
