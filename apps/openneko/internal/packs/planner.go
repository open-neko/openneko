package packs

import (
	"maps"
	"slices"
	"strings"
)

type InstalledArtifact struct {
	Kind            ArtifactKind
	Key             string
	TargetRef       string
	DesiredHash     string
	LastAppliedHash string
	CurrentHash     *string
	Ownership       string
}

type PlanEntry struct {
	Action      string       `json:"action"`
	Kind        ArtifactKind `json:"kind"`
	Key         string       `json:"key"`
	TargetRef   string       `json:"targetRef"`
	DesiredHash *string      `json:"desiredHash"`
	CurrentHash *string      `json:"currentHash"`
	Reason      string       `json:"reason,omitempty"`
}

type Plan struct {
	PackID     string      `json:"packId"`
	Version    string      `json:"version"`
	BundleHash string      `json:"bundleHash"`
	Entries    []PlanEntry `json:"entries"`
	Hash       string      `json:"hash"`
}

func sameHash(a *string, b string) bool { return a != nil && *a == b }

func desiredEntry(a Artifact, installed *InstalledArtifact) PlanEntry {
	desired := a.Hash
	e := PlanEntry{Kind: a.Kind, Key: a.Key, TargetRef: a.TargetRef, DesiredHash: &desired}
	if installed == nil {
		e.Action = "create"
		return e
	}
	e.CurrentHash = installed.CurrentHash
	switch {
	case installed.Ownership == "detached":
		e.Action, e.Reason = "conflict", "detached"
	case installed.Ownership == "retired":
		if installed.CurrentHash != nil && !sameHash(installed.CurrentHash, installed.LastAppliedHash) {
			e.Action, e.Reason = "conflict", "user_modified"
		} else {
			e.Action = "update"
		}
	case installed.CurrentHash == nil:
		e.Action, e.Reason = "conflict", "target_missing"
	case *installed.CurrentHash != installed.LastAppliedHash:
		e.Action, e.Reason = "conflict", "user_modified"
	case installed.DesiredHash == a.Hash:
		e.Action = "noop"
	default:
		e.Action = "update"
	}
	return e
}

// PlanBundle is planPack().
func PlanBundle(b *Bundle, installedArtifacts []InstalledArtifact) Plan {
	installed := map[string]*InstalledArtifact{}
	var order []string
	for i := range installedArtifacts {
		id := string(installedArtifacts[i].Kind) + ":" + installedArtifacts[i].Key
		if _, seen := installed[id]; !seen {
			order = append(order, id)
		}
		installed[id] = &installedArtifacts[i]
	}
	entries := []PlanEntry{}
	for _, a := range b.Artifacts {
		id := string(a.Kind) + ":" + a.Key
		entries = append(entries, desiredEntry(a, installed[id]))
		delete(installed, id)
	}
	for _, id := range order {
		a, ok := installed[id]
		if !ok || a.Ownership == "detached" || a.Ownership == "retired" {
			continue
		}
		modified := !sameHash(a.CurrentHash, a.LastAppliedHash)
		e := PlanEntry{Kind: a.Kind, Key: a.Key, TargetRef: a.TargetRef, CurrentHash: a.CurrentHash, Action: "retire", Reason: "removed_from_pack"}
		if modified {
			e.Action, e.Reason = "conflict", "user_modified"
		}
		entries = append(entries, e)
	}
	slices.SortStableFunc(entries, func(x, y PlanEntry) int {
		return localeCompare(string(x.Kind)+":"+x.Key, string(y.Kind)+":"+y.Key)
	})
	p := Plan{PackID: b.Manifest.Metadata.ID, Version: b.Manifest.Metadata.Version, BundleHash: b.BundleHash, Entries: entries}
	p.Hash = mustHash(map[string]any{"packId": p.PackID, "version": p.Version, "bundleHash": p.BundleHash, "entries": entries})
	return p
}

// Permissions is what the review card shows, in business words.
func Permissions(b *Bundle) map[string]string {
	database, apiWrite := "No database", "None"
	for _, a := range b.Artifacts {
		if a.Kind != KindSource {
			continue
		}
		src := a.Record()
		switch src["kind"] {
		case "database":
			database = "Reads only. It changes nothing."
		case "api":
			caps, _ := src["capabilities"].(map[string]any)
			if caps["api.write"] == true || caps["api.delete"] == true {
				apiWrite = "Each kind of change works only after an admin turns it on."
			}
		}
	}
	out := map[string]string{"database": database, "apiWrite": apiWrite}
	if n := len(b.Manifest.OAuth); n > 0 {
		scopes := map[string]bool{}
		for _, c := range b.Manifest.OAuth {
			for _, s := range c.Scopes {
				scopes[s] = true
			}
		}
		out["oauth"] = countWords(n, "account") + " with " + countWords(len(scopes), "permission")
	}
	if len(b.Manifest.Permissions.Network) > 0 {
		out["network"] = joinComma(b.Manifest.Permissions.Network)
	}
	money := moneyFields(b.Artifacts)
	if len(money.counted) > 0 {
		out["moneyCounted"] = joinComma(slices.Sorted(maps.Keys(money.counted)))
	}
	if len(money.none) > 0 {
		out["noMoney"] = joinComma(slices.Sorted(maps.Keys(money.none)))
	}
	for k, v := range b.Manifest.Permissions.Review {
		out[k] = v
	}
	return out
}

// PermissionFields is the raw field names behind the money lines of the
// review card, for its details part.
func PermissionFields(b *Bundle) map[string][]string {
	money := moneyFields(b.Artifacts)
	out := map[string][]string{}
	if len(money.countedRaw) > 0 {
		out["moneyCounted"] = slices.Sorted(maps.Keys(money.countedRaw))
	}
	if len(money.noneRaw) > 0 {
		out["noMoney"] = slices.Sorted(maps.Keys(money.noneRaw))
	}
	return out
}

func countWords(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return itoa(n) + " " + noun + "s"
}

var fieldWords = strings.NewReplacer("_", " ", ".", " ")

type moneyFieldSet struct {
	counted, none, countedRaw, noneRaw map[string]bool
}

// moneyFields lists the fields whose money the changes count and the fields
// that the pack says carry no money, in words and as raw names. Money in a
// keyed list shows the labels of its codes; other lists show their name. A
// field with no money shows in words only when the pack gives it a label.
func moneyFields(artifacts []Artifact) moneyFieldSet {
	set := moneyFieldSet{map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}}
	for _, a := range artifacts {
		if a.Kind != KindAction {
			continue
		}
		adapter, _ := a.Record()["adapter"].(map[string]any)
		operations, _ := adapter["operations"].(map[string]any)
		for _, o := range operations {
			op, _ := o.(map[string]any)
			units, _ := op["units"].(map[string]any)
			for field, u := range units {
				unit, _ := u.(map[string]any)
				by, _ := unit["unitBy"].(map[string]any)
				values, _ := by["values"].(map[string]any)
				if unit["unit"] != "money" && !slices.Contains(slices.Collect(maps.Values(values)), any("money")) {
					continue
				}
				set.countedRaw[field] = true
				lists, _ := unit["in"].([]any)
				if len(lists) == 0 {
					set.counted[fieldWords.Replace(field)] = true
				}
				for _, l := range lists {
					entry, _ := l.(map[string]any)
					list, _ := entry["list"].(string)
					codes, _ := entry["codes"].([]any)
					if len(codes) == 0 {
						set.counted[fieldWords.Replace(list)] = true
						continue
					}
					labels, _ := entry["labels"].(map[string]any)
					for _, c := range codes {
						code, _ := c.(string)
						if label, ok := labels[code].(string); ok && strings.TrimSpace(label) != "" {
							set.counted[strings.TrimSpace(label)] = true
						} else {
							set.counted[fieldWords.Replace(code)] = true
						}
					}
				}
			}
			list, _ := op["noMoney"].([]any)
			labels, _ := op["fieldLabels"].(map[string]any)
			for _, f := range list {
				if field, ok := f.(string); ok {
					set.noneRaw[field] = true
					if label, ok := labels[field].(string); ok && strings.TrimSpace(label) != "" {
						set.none[strings.TrimSpace(label)] = true
					}
				}
			}
		}
	}
	return set
}
