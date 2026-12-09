package gjstore

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestInlineSourceFilesNeedsNoOtherFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "specs"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"key.pem": "PEM TEXT\n", "specs/pets.yaml": "openapi: 3.0.0\n", "specs/notes.txt": "x"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	out, err := InlineSourceFiles([]byte(`sources:
  - name: sales
    kind: database
    type: snowflake
    private_key_path: key.pem
  - name: pets_api
    kind: api
    specs_dir: ./specs
    specs:
      pets:
        auth: {scheme: basic, username: u, password: p}
tables: []
`), dir)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Sources []struct {
			Name     string
			KeyPath  string `yaml:"private_key_path"`
			KeyPEM   string `yaml:"private_key_pem"`
			SpecsDir string `yaml:"specs_dir"`
			Specs    map[string]struct {
				Document string
				Auth     map[string]string
			}
		}
	}
	if err := yaml.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	sales, pets := got.Sources[0], got.Sources[1]
	if sales.KeyPath != "" || sales.KeyPEM != "PEM TEXT\n" {
		t.Fatalf("%+v", sales)
	}
	if pets.SpecsDir != "" || len(pets.Specs) != 1 || pets.Specs["pets"].Document != "openapi: 3.0.0\n" || pets.Specs["pets"].Auth["password"] != "p" {
		t.Fatalf("%+v", pets)
	}
	if _, err := InlineSourceFiles([]byte("sources:\n  - name: a\n    kind: api\n    specs_dir: missing\n"), dir); err == nil || !strings.Contains(err.Error(), "OpenAPI folder of source a") {
		t.Fatalf("%v", err)
	}
}
