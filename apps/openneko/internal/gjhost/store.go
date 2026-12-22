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

// The names under which serve gives the DeepORG child its store.
const (
	StoreURLEnv  = "OPENNEKO_GRAPHJIN_STORE_DATABASE_URL"
	StoreKeyEnv  = "OPENNEKO_GRAPHJIN_STORE_KEY"
	JWTSecretEnv = "OPENNEKO_GRAPHJIN_JWT_SECRET"
)

// ArtifactStoreEnv set to off runs DeepORG with no artifact store.
const ArtifactStoreEnv = "OPENNEKO_GRAPHJIN_ARTIFACT_STORE"

func artifactStoreOff() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(ArtifactStoreEnv))) {
	case "off", "false", "0", "no":
		return true
	}
	return false
}

// Store is the database that holds the customer DeepORG configuration,
// the key that encrypts it and the secret that signs the tokens DeepORG
// accepts.
type Store struct{ URL, SealKey, JWTSecret string }

func StoreFromEnv() Store {
	get := func(name string) string { return strings.TrimSpace(os.Getenv(name)) }
	return Store{URL: get(StoreURLEnv), SealKey: get(StoreKeyEnv), JWTSecret: get(JWTSecretEnv)}
}

func (s Store) Set() bool { return s.URL != "" && s.SealKey != "" && s.JWTSecret != "" }

// ChangedReason is in the exit text of a child that stops for a new
// stored configuration.
const ChangedReason = "the stored configuration changed"

var errStoredConfigChanged = errors.New(ChangedReason)

// NoStoredConfig is the version of a store that holds no configuration.
const NoStoredConfig = "none"

// BaseConfig holds the settings that DeepORG refuses in a stored
// configuration. OpenNeko sets them in code at each start. It leaves
// artifacts to DeepORG, which keeps them in the store: DeepORG watches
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

// loadStored lays doc over the base settings, as DeepORG does at a start.
func loadStored(doc, jwtSecret, configDir string) (*serv.Config, error) {
	if err := serv.ValidateStoredConfig(doc); err != nil {
		return nil, err
	}
	base, err := BaseConfig(jwtSecret)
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
	// DeepORG's artifact store must be on for the store watch. These parts
	// of DeepORG follow it by default and stay off: OpenNeko has its own
	// agent, memory, tasks and watches.
	conf.Agent.Enabled, conf.Agent.Lead.Enabled = false, false
	conf.Memory.Enabled = false
	conf.Core.Watches.Enabled, conf.Core.Watches.Runner = false, "off"
	conf.Core.Tasks.Enabled, conf.Core.Threads.Enabled = false, false
	if artifactStoreOff() {
		conf.Core.Artifacts.Enabled, conf.Core.Artifacts.Source = false, ""
	}
	return conf, nil
}

// CheckStored loads doc as a start does and runs DeepORG's config checks.
func CheckStored(doc, jwtSecret, configDir string) error {
	conf, err := loadStored(doc, jwtSecret, configDir)
	if err != nil {
		return err
	}
	// DeepORG keeps its artifacts in the store and adds that source at a
	// start, after its own source checks.
	conf.Core.Artifacts.Enabled, conf.Core.Artifacts.Source = false, ""
	conf.Core.Watches.Enabled, conf.Core.Tasks.Enabled = false, false
	return conf.Core.Validate()
}

// storedConfig loads the stored configuration and its version. It returns
// a nil config when the store holds no configuration yet.
func storedConfig(store Store, configDir string) (*serv.Config, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	version, err := serv.StoredConfigVersion(ctx, store.URL)
	if err != nil {
		return nil, "", fmt.Errorf("read the version of the stored DeepORG configuration: %w", err)
	}
	if version == NoStoredConfig {
		return nil, version, nil
	}
	doc, err := serv.ReadStoredConfig(ctx, store.URL, store.SealKey)
	if err != nil {
		return nil, "", fmt.Errorf("read the stored DeepORG configuration: %w", err)
	}
	conf, err := loadStored(doc, store.JWTSecret, configDir)
	if err != nil {
		return nil, "", err
	}
	conf.SetStore(store.URL, store.SealKey)
	conf.SetStoreVersion(version)
	return conf, version, nil
}

// fixedKeys are the settings of a config file that the stored document does
// not hold: DeepORG refuses them, or OpenNeko sets them in BaseConfig.
var fixedKeys = map[string]bool{
	"mode": true, "production": true, "host_port": true, "auth": true, "auth_fail_block": true,
	"secrets": true, "artifacts": true, "config_path": true,
	"app_name": true, "web_ui": true, "reload_on_config_change": true, "admin_secret_key": true, "secret_key": true,
}

// StoredDocument turns the text of a config file into the document that
// the store holds: the file without its fixed settings.
func StoredDocument(file []byte) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(file, &doc); err != nil {
		return nil, fmt.Errorf("the DeepORG configuration is not valid YAML: %w", err)
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("the DeepORG configuration must be a YAML object")
	}
	root := doc.Content[0]
	kept := root.Content[:0]
	for i := 0; i+1 < len(root.Content); i += 2 {
		if !fixedKeys[root.Content[i].Value] {
			kept = append(kept, root.Content[i], root.Content[i+1])
		}
	}
	root.Content = kept
	return yaml.Marshal(&doc)
}
