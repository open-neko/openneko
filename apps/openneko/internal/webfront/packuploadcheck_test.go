package webfront

import (
	"archive/zip"
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/open-neko/neko/apps/openneko/internal/packs"
)

func TestEveryPackPassesTheUploadCheck(t *testing.T) {
	var roots []string
	for _, parent := range []string{filepath.Join("..", "..", "..", "..", "packs"), filepath.Join("..", "packs", "testdata")} {
		entries, err := os.ReadDir(parent)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if _, err := os.Stat(filepath.Join(parent, e.Name(), "pack.yaml")); err == nil {
				roots = append(roots, filepath.Join(parent, e.Name()))
			}
		}
	}
	if len(roots) < 8 {
		t.Fatalf("found %d packs", len(roots))
	}
	for _, root := range roots {
		t.Run(filepath.Base(root), func(t *testing.T) {
			bundle, cleanup, err := packs.StageArchive(t.Context(), uploadArchive(t, root), t.TempDir(), nil)
			if err != nil {
				t.Fatalf("upload: %v", err)
			}
			defer cleanup()
			supplied := &jsObj{vals: map[string]any{}}
			for _, in := range bundle.Manifest.Inputs {
				if in.Default != nil || in.Required != nil && !*in.Required {
					continue
				}
				switch in.Type {
				case "url":
					supplied.set(in.Key, "https://pack.example")
				case "integer":
					supplied.set(in.Key, float64(1))
				case "boolean":
					supplied.set(in.Key, true)
				case "timezone":
					supplied.set(in.Key, "UTC")
				case "enum":
					supplied.set(in.Key, (*in.Values)[0])
				default:
					supplied.set(in.Key, "value")
				}
			}
			inputs, err := resolvePackInputs(bundle, supplied)
			if err != nil {
				t.Fatalf("inputs: %v", err)
			}
			secrets := map[string]string{}
			for _, s := range bundle.Manifest.Secrets {
				secrets[s.Key] = "placeholder-secret"
			}
			if !packHasTableLimits(bundle) {
				if _, err := packQueryTables(bundle, map[string]string{}); err != nil {
					t.Fatalf("review: %v", err)
				}
			}
			plain, _ := plainJSON(inputs).(map[string]any)
			if err := declarativePackChecks(bundle, plain, secrets, map[string]string{}); err != nil {
				t.Fatalf("review: %v", err)
			}
		})
	}
}

// uploadArchive zips a pack folder with the files that an upload takes.
func uploadArchive(t *testing.T, dir string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	top := filepath.Base(dir)
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		name := filepath.ToSlash(filepath.Join(top, rel))
		if d.IsDir() {
			_, err := zw.Create(name + "/")
			return err
		}
		if !slices.Contains([]string{".yaml", ".yml", ".json", ".md", ".gql", ".graphql"}, strings.ToLower(filepath.Ext(p))) {
			return nil
		}
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		_, err = w.Write(raw)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
