package webfront

// check-pack.sh lays this file over apps/openneko/internal/webfront with
// go test -overlay. It runs the upload check and the review check of a pack
// folder with no server. It is not part of the build.

import (
	"archive/zip"
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/open-neko/neko/apps/openneko/internal/packs"
)

func TestPackCheckFolder(t *testing.T) {
	dir := os.Getenv("PACKCHECK_DIR")
	if dir == "" {
		t.Skip("set PACKCHECK_DIR")
	}
	var bundle *packs.Bundle
	var err error
	if os.Getenv("PACKCHECK_FOLDER") != "" {
		if bundle, err = packs.LoadBundle(dir); err != nil {
			t.Fatalf("PACK CHECK FAILED (load): %v", err)
		}
		if retired := bundle.RetiredFields(); len(retired) > 0 {
			t.Fatalf("PACK CHECK FAILED (load): OpenNeko no longer reads these fields: %v", retired)
		}
	} else {
		archive, err := zipFolder(dir)
		if err != nil {
			t.Fatalf("PACK CHECK FAILED (zip): %v", err)
		}
		var cleanup func()
		bundle, cleanup, err = packs.StageArchive(context.Background(), archive, t.TempDir(), nil)
		if err != nil {
			t.Fatalf("PACK CHECK FAILED (load): %v", err)
		}
		defer cleanup()
	}
	supplied := &jsObj{vals: map[string]any{}}
	if raw := os.Getenv("PACKCHECK_INPUTS"); raw != "" {
		v, err := jsParse([]byte(raw))
		obj, ok := v.(*jsObj)
		if err != nil || !ok {
			t.Fatalf("PACK CHECK FAILED (inputs): the inputs must be one JSON object")
		}
		supplied = obj
	}
	inputs, err := resolvePackInputs(bundle, supplied)
	if err != nil {
		t.Fatalf("PACK CHECK FAILED (inputs): %v", err)
	}
	secrets := map[string]string{}
	for _, s := range bundle.Manifest.Secrets {
		secrets[s.Key] = "placeholder-secret"
	}
	if !packHasTableLimits(bundle) {
		if _, err := packQueryTables(bundle, map[string]string{}); err != nil {
			t.Fatalf("PACK CHECK FAILED (review): %v", err)
		}
	}
	plain, _ := plainJSON(inputs).(map[string]any)
	if err := declarativePackChecks(bundle, plain, secrets, map[string]string{}); err != nil {
		t.Fatalf("PACK CHECK FAILED (review): %v", err)
	}
	if missing := bundle.Manifest.UnlabeledFields(); len(missing) > 0 {
		t.Logf("PACK CHECK WARNING: these fields have no label, so the setup form shows their key: %v", missing)
	}
	t.Logf("PACK CHECK PASSED: %s@%s, %d artifacts", bundle.Manifest.Metadata.ID, bundle.Manifest.Metadata.Version, len(bundle.Artifacts))
}

func zipFolder(dir string) ([]byte, error) {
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
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
