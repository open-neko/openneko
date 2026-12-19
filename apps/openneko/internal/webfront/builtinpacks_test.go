package webfront

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/open-neko/neko/apps/openneko/assets"
	"github.com/open-neko/neko/apps/openneko/internal/packs"
)

func TestBuiltinPackIndexMatchesThePacksFolder(t *testing.T) {
	root := filepath.Join("..", "..", "..", "..", "packs")
	dirs, err := embeddedPackDirs(root)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{}
	for _, id := range dirs {
		if _, err := os.Stat(filepath.Join(root, id, "pack.yaml")); err != nil {
			continue
		}
		bundle, err := packs.LoadBundle(filepath.Join(root, id))
		if err != nil {
			t.Fatal(err)
		}
		legacy := map[string][]string{}
		actions := map[string]any{}
		for _, art := range bundle.Artifacts {
			if record := art.Record(); art.Kind == packs.KindAction && (record["label"] != nil || record["bodyChecks"] != nil) {
				words := map[string]any{}
				for _, k := range []string{"label", "bodyChecks"} {
					if v, has := record[k]; has {
						words[k] = v
					}
				}
				actions[packString(record["kind"])] = words
			}
			adapter, _ := art.Record()["adapter"].(map[string]any)
			names, _ := adapter["legacyKinds"].([]any)
			for _, name := range names {
				role, _ := adapter["kind"].(string)
				if n := name.(string); !slices.Contains(legacy[n], role) {
					legacy[n] = append(legacy[n], role)
					slices.Sort(legacy[n])
				}
			}
		}
		entry := map[string]any{"legacyKinds": legacy}
		if len(actions) > 0 {
			entry["actions"] = actions
		}
		want[id] = entry
	}
	text, _ := json.MarshalIndent(map[string]any{"packs": want}, "", "  ")
	text = append(text, '\n')
	if os.Getenv("OPENNEKO_UPDATE_PACK_INDEX") == "1" {
		if err := os.WriteFile(filepath.Join("..", "..", "assets", "packs", "builtin.json"), text, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if string(assets.BuiltinPacks) != string(text) {
		t.Errorf("assets/packs/builtin.json is out of date. Run this test with OPENNEKO_UPDATE_PACK_INDEX=1.\nwant:\n%s", text)
	}
}

func TestBuiltinPacksNeedNoFolder(t *testing.T) {
	t.Setenv("OPENNEKO_PACKS_DIR", t.TempDir())
	if !slices.Contains(builtinPackIDs(), "magento") {
		t.Errorf("built-in ids: %v", builtinPackIDs())
	}
	def, ok := parseChangesetDefinition([]byte(`{"kind":"a.b","domain":"d","adapter":{"kind":"magento_changeset","operations":{"x":{}}}}`))
	if !ok || def.role() != adapterChangeset || !def.outdated() {
		t.Errorf("an old definition with no packs folder: %v %+v", ok, def)
	}
}
