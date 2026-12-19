package webfront

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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

	for _, address := range []string{"169.254.169.254", "0.0.0.0", "224.0.0.1"} {
		run := magentoProbeRun(t, bundle, map[string]any{"magento.base_url": "http://" + address}, nil, packProbeClient)
		if err := run.probe(context.Background(), magentoProbe(t, bundle, "magento-version")); err == nil || !strings.Contains(err.Error(), "does not check") {
			t.Errorf("%s: %v", address, err)
		}
	}
}
