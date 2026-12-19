package webfront

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/open-neko/neko/apps/openneko/internal/datarole"
)

func TestADataRootNeedsTheDataSecretOnlyInTheDataRoleMode(t *testing.T) {
	refuses := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusUnauthorized) }))
	t.Cleanup(refuses.Close)
	t.Setenv("OPENNEKO_GRAPHJIN_CONFIG", "/data/deeporg/agentic.yml")
	t.Setenv("OPENNEKO_BUILTIN_GRAPHJIN_URL", "http://127.0.0.1:8081")
	t.Setenv("OPENNEKO_SERVE_URL", refuses.URL)
	t.Setenv(datarole.SecretEnv, "")
	a := &API{}
	if DataRoleState() != nil || !a.managesDataRoot(t.Context(), "http://127.0.0.1:8081/api/v1/graphql") {
		t.Fatal("the laptop does not know its DeepORG by address")
	}
	t.Setenv(datarole.SecretEnv, "planted-data-secret")
	if a.managesDataRoot(t.Context(), "http://127.0.0.1:8081/api/v1/graphql") {
		t.Fatal("core managed a data service that did not prove the secret")
	}
}
