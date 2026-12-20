package datarole

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/open-neko/neko/apps/openneko/internal/gjhost"
)

func running() (gjhost.State, error) {
	return gjhost.State{State: gjhost.StateRunning, ConfigVersion: "7"}, nil
}

func TestTheDataRoleRefusesACallerWithoutTheSecret(t *testing.T) {
	srv := httptest.NewServer(Handler("planted-data-secret", running))
	t.Cleanup(srv.Close)
	res, err := http.Post(srv.URL+StatePath, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a caller with no proof got %d", res.StatusCode)
	}
	if _, _, err := (Client{URL: srv.URL, Secret: "another-secret"}).State(context.Background()); !errors.Is(err, ErrNotManaged) {
		t.Fatalf("a caller with another secret got %v", err)
	}
	st, found, err := Client{URL: srv.URL, Secret: "planted-data-secret"}.State(context.Background())
	if err != nil || !found || st.ConfigVersion != "7" {
		t.Fatalf("core with the secret got %+v %v %v", st, found, err)
	}
}

func TestCoreRefusesADataServiceThatDoesNotProveTheSecret(t *testing.T) {
	var seen http.Header
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Clone()
		_, _ = w.Write([]byte(`{"proof":"00","state":{"state":"running"}}`))
	}))
	t.Cleanup(fake.Close)
	if _, _, err := (Client{URL: fake.URL, Secret: "planted-data-secret"}).State(context.Background()); !errors.Is(err, ErrNotManaged) {
		t.Fatalf("core accepted a service without the secret: %v", err)
	}
	for name, values := range seen {
		for _, v := range values {
			if v == "planted-data-secret" {
				t.Fatalf("the call sent the secret in %s", name)
			}
		}
	}
}
