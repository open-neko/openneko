package gjstore

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// seal writes a keystore file as GraphJin 3.21 wrote it.
func seal(t *testing.T, dir string, key []byte, values map[string]string) {
	t.Helper()
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	entries := map[string]keystoreEntry{}
	for ref, value := range values {
		nonce := make([]byte, gcm.NonceSize())
		if _, err := rand.Read(nonce); err != nil {
			t.Fatal(err)
		}
		entries[ref] = keystoreEntry{Nonce: base64.StdEncoding.EncodeToString(nonce),
			Ciphertext: base64.StdEncoding.EncodeToString(gcm.Seal(nil, nonce, []byte(value), []byte(keystorePrefix+ref)))}
	}
	raw, err := yaml.Marshal(map[string]any{"version": 1, "secrets": entries})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, keystoreFile), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func shippedSeed(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "db", "graphjin", "customer.sources.example.yml"))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestImportTurnsAFileConfigIntoAStoreDocument(t *testing.T) {
	dir := t.TempDir()
	key := []byte("0123456789abcdef0123456789abcdef")
	seal(t, dir, key, map[string]string{
		"gjsecret://sources/erp/password":          "erp-pass",
		"gjsecret://sources/crm/headers/X-Api-Key": "crm-key",
	})
	pem := "-----BEGIN PRIVATE KEY-----\nMIIabc\n-----END PRIVATE KEY-----\n"
	if err := os.WriteFile(filepath.Join(dir, "snow.p8"), []byte(pem), 0o600); err != nil {
		t.Fatal(err)
	}
	file := strings.NewReplacer(
		"REPLACE_WITH_BASE64_32_BYTE_KEY", base64.StdEncoding.EncodeToString(key),
		"REPLACE_WITH_PER_ORG_SECRET_B64", "c2VjcmV0LXNlY3JldC1zZWNyZXQtc2VjcmV0LXNlY3JldA==",
		"sources: []", `sources:
  - name: erp
    kind: database
    type: postgres
    host: erp.internal
    user: reader
    password: gjsecret://sources/erp/password
    read_only: true
  - name: crm
    kind: api
    specs_dir: /config/specs
    headers:
      X-Api-Key: gjsecret://sources/crm/headers/X-Api-Key
  - name: warehouse
    kind: database
    type: snowflake
    private_key_path: snow.p8
    read_only: true`,
	).Replace(shippedSeed(t))

	got, err := Import([]byte(file), dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Secrets != 2 || got.KeyFiles != 1 {
		t.Fatalf("resolved %d secrets and %d key files, want 2 and 1", got.Secrets, got.KeyFiles)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(got.Document, &doc); err != nil {
		t.Fatal(err)
	}
	for _, fixed := range []string{"mode", "production", "host_port", "auth", "auth_fail_block", "secrets", "artifacts", "app_name", "reload_on_config_change"} {
		if _, ok := doc[fixed]; ok {
			t.Errorf("the document holds the fixed setting %s", fixed)
		}
	}
	for _, kept := range []string{"roles", "identity", "system", "blocklist", "mcp", "sources"} {
		if _, ok := doc[kept]; !ok {
			t.Errorf("the document lost %s", kept)
		}
	}
	text := string(got.Document)
	if strings.Contains(text, secretRef) || strings.Contains(text, "private_key_path") {
		t.Fatalf("the document still points at a file:\n%s", text)
	}
	sources := doc["sources"].([]any)
	if pw := sources[0].(map[string]any)["password"]; pw != "erp-pass" {
		t.Errorf("erp password = %v", pw)
	}
	crm := sources[1].(map[string]any)
	if crm["headers"].(map[string]any)["X-Api-Key"] != "crm-key" || crm["specs_dir"] != "specs" {
		t.Errorf("crm = %v", crm)
	}
	if sources[2].(map[string]any)["private_key_pem"] != pem {
		t.Errorf("warehouse = %v", sources[2])
	}
	s := &Store{JWTSecret: "c2VjcmV0LXNlY3JldC1zZWNyZXQtc2VjcmV0LXNlY3JldA==", Dir: dir}
	if err := os.MkdirAll(filepath.Join(dir, "specs"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := s.Check(got.Document); err != nil {
		t.Fatalf("GraphJin refuses the imported document: %v", err)
	}
}

func TestImportStopsOnASecretItCannotOpen(t *testing.T) {
	dir := t.TempDir()
	seal(t, dir, []byte("0123456789abcdef0123456789abcdef"), map[string]string{"gjsecret://sources/erp/password": "x"})
	for name, file := range map[string]string{
		"wrong key": "secrets:\n  keystore:\n    key: " + base64.StdEncoding.EncodeToString([]byte("ffffffffffffffffffffffffffffffff")) + "\nsources:\n  - name: erp\n    password: gjsecret://sources/erp/password\n",
		"no entry":  "secrets:\n  keystore:\n    key: " + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")) + "\nsources:\n  - name: erp\n    password: gjsecret://sources/other/password\n",
		"no key":    "sources:\n  - name: erp\n    password: gjsecret://sources/erp/password\n",
	} {
		if _, err := Import([]byte(file), dir); err == nil {
			t.Errorf("%s: the import did not stop", name)
		}
	}
}

func TestImportOfTheShippedSeedsNeedsNoKeystore(t *testing.T) {
	for _, name := range []string{"customer.sources.example.yml", "dev.sources.example.yml", "dev.example.yml"} {
		raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "db", "graphjin", name))
		if err != nil {
			t.Fatal(err)
		}
		got, err := Import(raw, t.TempDir())
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		s := &Store{JWTSecret: "c2VjcmV0LXNlY3JldC1zZWNyZXQtc2VjcmV0LXNlY3JldA==", Dir: t.TempDir()}
		if err := s.Check(got.Document); err != nil {
			t.Errorf("%s: GraphJin refuses the document: %v", name, err)
		}
	}
}
