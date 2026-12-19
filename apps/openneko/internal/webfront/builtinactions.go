package webfront

import (
	"encoding/json"
	"sync"

	"github.com/open-neko/neko/apps/openneko/assets"
)

type builtinAction struct {
	Label      string      `json:"label"`
	BodyChecks []bodyCheck `json:"bodyChecks"`
}

// builtinActionWords are the label and body checks of each built-in pack
// action in this version. They also hold for an action that an older pack
// version stored.
var builtinActionWords = sync.OnceValue(func() map[string]builtinAction {
	var index struct {
		Packs map[string]struct {
			Actions map[string]builtinAction `json:"actions"`
		} `json:"packs"`
	}
	if err := json.Unmarshal(assets.BuiltinPacks, &index); err != nil {
		panic("assets/packs/builtin.json: " + err.Error())
	}
	out := map[string]builtinAction{}
	for _, pack := range index.Packs {
		for kind, action := range pack.Actions {
			out[kind] = action
		}
	}
	return out
})
