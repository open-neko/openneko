package cli

import (
	"os"
	"slices"
	"testing"
)

func TestTheRunnerDropsEverySecretOfWebAndServe(t *testing.T) {
	planted := map[string]string{"OPENNEKO_SECRET_KEY": "k", "NEKO_PG_PASSWORD": "p", "OPENNEKO_DATABASE_URL": "postgres://x",
		"OPENAI_API_KEY": "sk", "OPENNEKO_DATA_SECRET": "d", "OPENNEKO_STATE_BUCKET_SECRET": "b"}
	for k, v := range planted {
		t.Setenv(k, v)
	}
	t.Setenv("OPENNEKO_RUNNER_SECRET", "kept")
	environ := []string{"OPENNEKO_RUNNER_SECRET=kept"}
	for k, v := range planted {
		environ = append(environ, k+"="+v)
	}
	names := dropRunnerSecrets(environ)
	for k := range planted {
		if os.Getenv(k) != "" || !slices.Contains(names, k) {
			t.Errorf("the runner kept %s", k)
		}
	}
	if os.Getenv("OPENNEKO_RUNNER_SECRET") != "kept" {
		t.Error("the runner dropped its own secret")
	}
}
