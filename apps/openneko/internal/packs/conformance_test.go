package packs

import (
	"os"
	"slices"
	"testing"
)

func TestBuiltinPacksConform(t *testing.T) {
	entries, err := os.ReadDir(repoPath("packs"))
	if err != nil {
		t.Fatal(err)
	}
	loaded := 0
	for _, e := range entries {
		if !e.IsDir() || !PackIDPattern.MatchString(e.Name()) {
			continue
		}
		if _, err := os.Stat(repoPath("packs", e.Name(), "pack.yaml")); err != nil {
			continue
		}
		b, err := LoadBundle(repoPath("packs", e.Name()))
		if err != nil {
			t.Errorf("%s: %v", e.Name(), err)
			continue
		}
		loaded++
		if b.Manifest.Metadata.ID != e.Name() {
			t.Errorf("%s: manifest id %s", e.Name(), b.Manifest.Metadata.ID)
		}
		if (b.Manifest.Management != nil) != (b.Page != nil) {
			t.Errorf("%s: management and page disagree", e.Name())
		}
		for _, art := range b.Artifacts {
			adapter, _ := art.Record()["adapter"].(map[string]any)
			legacy, _ := adapter["legacyKinds"].([]any)
			for _, name := range legacy {
				if slices.Contains([]any{"changeset", "changeset_undo", "handoff"}, name) {
					t.Errorf("%s %s: legacy name %v is a current adapter kind", e.Name(), art.Key, name)
				}
			}
		}
	}
	if loaded == 0 {
		t.Fatal("no built-in pack loaded")
	}
}
