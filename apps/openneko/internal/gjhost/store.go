package gjhost

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dosco/graphjin/serv/v3"
	"gopkg.in/yaml.v3"
)

// The names under which serve gives the GraphJin child its store.
const (
	StoreURLEnv  = "OPENNEKO_GRAPHJIN_STORE_DATABASE_URL"
	StoreKeyEnv  = "OPENNEKO_GRAPHJIN_STORE_KEY"
	JWTSecretEnv = "OPENNEKO_GRAPHJIN_JWT_SECRET"
)

// Store is the database that holds the customer GraphJin configuration,
// the key that encrypts it and the secret that signs the tokens GraphJin
// accepts.
type Store struct{ URL, SealKey, JWTSecret string }

func StoreFromEnv() Store {
	get := func(name string) string { return strings.TrimSpace(os.Getenv(name)) }
	return Store{URL: get(StoreURLEnv), SealKey: get(StoreKeyEnv), JWTSecret: get(JWTSecretEnv)}
}

func (s Store) Set() bool { return s.URL != "" && s.SealKey != "" && s.JWTSecret != "" }

var errStoredConfigChanged = errors.New("the stored configuration changed")

const noStoredConfig = "none"

// BaseConfig holds the settings that GraphJin refuses in a stored
// configuration. OpenNeko sets them in code at each start. It leaves
// artifacts to GraphJin, which keeps them in the store: GraphJin watches
// the store for a new configuration only with its artifact store on.
func BaseConfig(jwtSecret string) (string, error) {
	base := map[string]any{
		"app_name":        "OpenNeko Customer Data",
		"mode":            "agentic",
		"production":      true,
		"web_ui":          false,
		"auth_fail_block": true,
		"auth":            map[string]any{"type": "jwt", "jwt": map[string]any{"secret": jwtSecret}},
		"sources":         []any{},
	}
	raw, err := yaml.Marshal(base)
	return string(raw), err
}

// storedConfig loads the base settings and the stored configuration. It
// returns nil when the store holds no configuration yet.
func storedConfig(store Store, configDir string) (*serv.Config, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	version, err := serv.StoredConfigVersion(ctx, store.URL)
	if err != nil {
		return nil, fmt.Errorf("read the version of the stored GraphJin configuration: %w", err)
	}
	if version == noStoredConfig {
		return nil, nil
	}
	doc, err := serv.ReadStoredConfig(ctx, store.URL, store.SealKey)
	if err != nil {
		return nil, fmt.Errorf("read the stored GraphJin configuration: %w", err)
	}
	base, err := BaseConfig(store.JWTSecret)
	if err != nil {
		return nil, err
	}
	merged, _, err := serv.MergeStoredConfig(base, doc)
	if err != nil {
		return nil, err
	}
	conf, err := serv.NewConfig(merged, "yaml")
	if err != nil {
		return nil, err
	}
	conf.Serv.ConfigPath = filepath.Clean(configDir)
	conf.SetStore(store.URL, store.SealKey)
	conf.SetStoreVersion(version)
	return conf, nil
}
