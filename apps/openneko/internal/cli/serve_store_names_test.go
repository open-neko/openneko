package cli

import (
	"testing"

	"github.com/open-neko/neko/apps/openneko/internal/gjhost"
	"github.com/open-neko/neko/apps/openneko/internal/native"
)

func TestServeAndTheGraphJinChildUseTheSameStoreNames(t *testing.T) {
	for got, want := range map[string]string{
		native.StoreDatabaseURLEnv: gjhost.StoreURLEnv,
		native.StoreKeyEnv:         gjhost.StoreKeyEnv,
		native.GraphJinJWTEnv:      gjhost.JWTSecretEnv,
	} {
		if got != want {
			t.Errorf("serve hands %s, the GraphJin child reads %s", got, want)
		}
	}
}
