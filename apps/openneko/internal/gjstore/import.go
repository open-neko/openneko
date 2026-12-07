package gjstore

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/open-neko/neko/apps/openneko/internal/gjconfig"
	"github.com/open-neko/neko/apps/openneko/internal/gjhost"
)

const (
	secretRef        = "gjsecret://"
	keystoreKeyEnv   = "GJ_SECRETS_KEYSTORE_KEY"
	keystoreFile     = "secrets.enc.yml"
	keystorePrefix   = "graphjin-keystore-v1:"
	keystoreNoKeySet = "REPLACE_WITH_BASE64_32_BYTE_KEY"
)

// Imported is a config file as a store document.
type Imported struct {
	Document []byte
	// Secrets is how many gjsecret:// references became their values.
	Secrets int
	// KeyFiles is how many private key files moved into the document.
	KeyFiles int
}

// Import turns the text of a config file in dir into the document for the
// store. Each gjsecret:// reference becomes its value from the keystore
// file, and each private key file becomes text in the document, so the
// document needs no file that holds a login.
func Import(file []byte, dir string) (Imported, error) {
	reconciled, err := gjconfig.ReconcileDocument(string(file))
	if err != nil {
		return Imported{}, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(reconciled.Content), &doc); err != nil {
		return Imported{}, fmt.Errorf("the GraphJin configuration is not valid YAML: %w", err)
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return Imported{}, errors.New("the GraphJin configuration must be a YAML object")
	}
	root := doc.Content[0]
	out := Imported{}
	keystore := &keystore{dir: dir, root: root}
	if err := resolveRefs(root, keystore, &out.Secrets); err != nil {
		return Imported{}, err
	}
	if sources := mapValue(root, "sources"); sources != nil && sources.Kind == yaml.SequenceNode {
		for _, source := range sources.Content {
			moved, err := inlineKeyFile(source, dir)
			if err != nil {
				return Imported{}, err
			}
			if moved {
				out.KeyFiles++
			}
		}
	}
	text, err := yaml.Marshal(&doc)
	if err != nil {
		return Imported{}, err
	}
	out.Document, err = gjhost.StoredDocument(text)
	return out, err
}

func mapValue(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func scalar(m *yaml.Node, key string) string {
	if v := mapValue(m, key); v != nil && v.Kind == yaml.ScalarNode {
		return strings.TrimSpace(v.Value)
	}
	return ""
}

type keystoreEntry struct {
	Nonce      string `yaml:"nonce"`
	Ciphertext string `yaml:"ciphertext"`
}

type keystore struct {
	dir     string
	root    *yaml.Node
	aead    cipher.AEAD
	entries map[string]keystoreEntry
}

func (k *keystore) load() error {
	if k.aead != nil {
		return nil
	}
	settings := mapValue(mapValue(k.root, "secrets"), "keystore")
	key := scalar(settings, "key")
	if key == "" || key == keystoreNoKeySet || strings.Contains(key, "${") {
		key = strings.TrimSpace(os.Getenv(keystoreKeyEnv))
	}
	raw, err := base64.StdEncoding.DecodeString(key)
	if err != nil || len(raw) != 32 {
		return fmt.Errorf("the configuration has %s references, and the keystore key (secrets.keystore.key or %s) is not 32 bytes of base64", secretRef, keystoreKeyEnv)
	}
	path := strings.TrimPrefix(scalar(settings, "path"), "/config/")
	if path == "" {
		path = keystoreFile
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(k.dir, path)
	}
	text, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read the keystore file: %w", err)
	}
	var file struct {
		Secrets map[string]keystoreEntry `yaml:"secrets"`
	}
	if err := yaml.Unmarshal(text, &file); err != nil {
		return fmt.Errorf("the keystore file %s is not valid YAML: %w", path, err)
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return err
	}
	if k.aead, err = cipher.NewGCM(block); err != nil {
		return err
	}
	k.entries = file.Secrets
	return nil
}

func (k *keystore) open(ref string) (string, error) {
	if err := k.load(); err != nil {
		return "", err
	}
	entry, ok := k.entries[ref]
	if !ok {
		return "", fmt.Errorf("the keystore file holds no entry for %s", ref)
	}
	nonce, err := base64.StdEncoding.DecodeString(entry.Nonce)
	if err != nil {
		return "", fmt.Errorf("keystore entry %s: %w", ref, err)
	}
	sealed, err := base64.StdEncoding.DecodeString(entry.Ciphertext)
	if err != nil {
		return "", fmt.Errorf("keystore entry %s: %w", ref, err)
	}
	plain, err := k.aead.Open(nil, nonce, sealed, []byte(keystorePrefix+ref))
	if err != nil {
		return "", fmt.Errorf("keystore entry %s does not open with the keystore key", ref)
	}
	return string(plain), nil
}

func resolveRefs(n *yaml.Node, k *keystore, count *int) error {
	if n.Kind == yaml.ScalarNode {
		if ref := strings.TrimSpace(n.Value); strings.HasPrefix(ref, secretRef) {
			value, err := k.open(ref)
			if err != nil {
				return err
			}
			n.SetString(value)
			*count++
		}
		return nil
	}
	for i, child := range n.Content {
		if n.Kind == yaml.MappingNode && i%2 == 0 {
			continue
		}
		if err := resolveRefs(child, k, count); err != nil {
			return err
		}
	}
	return nil
}

func inlineKeyFile(source *yaml.Node, dir string) (bool, error) {
	path := scalar(source, "private_key_path")
	if source.Kind != yaml.MappingNode || path == "" {
		return false, nil
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	pem, err := os.ReadFile(path)
	if err != nil {
		return false, fmt.Errorf("read the private key file of source %s: %w", scalar(source, "name"), err)
	}
	kept := source.Content[:0]
	for i := 0; i+1 < len(source.Content); i += 2 {
		switch source.Content[i].Value {
		case "private_key_path", "private_key_pem":
		default:
			kept = append(kept, source.Content[i], source.Content[i+1])
		}
	}
	value := &yaml.Node{}
	value.SetString(string(pem))
	source.Content = append(kept, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "private_key_pem"}, value)
	return true, nil
}
