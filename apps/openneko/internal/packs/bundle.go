package packs

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

type ArtifactKind string

const (
	KindSource        ArtifactKind = "source"
	KindRelationships ArtifactKind = "relationships"
	KindSpec          ArtifactKind = "spec"
	KindSavedQuery    ArtifactKind = "saved_query"
	KindMetric        ArtifactKind = "metric"
	KindWorkflow      ArtifactKind = "workflow"
	KindWatcher       ArtifactKind = "watcher"
	KindAction        ArtifactKind = "action"
	KindPolicy        ArtifactKind = "policy"
	KindSkill         ArtifactKind = "skill"
)

type Artifact struct {
	Kind      ArtifactKind `json:"kind"`
	Key       string       `json:"key"`
	TargetRef string       `json:"targetRef"`
	Path      string       `json:"path"`
	Hash      string       `json:"hash"`
	Content   any          `json:"content"`
}

// Record is the artifact content as an object, or an empty one.
func (a Artifact) Record() map[string]any {
	m, _ := a.Content.(map[string]any)
	if m == nil {
		return map[string]any{}
	}
	return m
}

type Bundle struct {
	Root         string
	Manifest     *Manifest
	ManifestHash string
	BundleHash   string
	Artifacts    []Artifact
	Controls     *Controls
	Probes       *Probes
	Page         *Page
	Upload       *Upload
}

var (
	collatorMu sync.Mutex
	collator   = collate.New(language.Und)
)

// localeCompare orders strings as String.prototype.localeCompare() does.
func localeCompare(a, b string) int {
	collatorMu.Lock()
	defer collatorMu.Unlock()
	return collator.CompareString(a, b)
}

func stableFileKey(kind ArtifactKind, file string) string {
	base := filepath.Base(file)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	return string(kind) + "." + strings.ReplaceAll(stem, "_", "-")
}

func outside(rel string) bool {
	return rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel)
}

// safePath is assertSafePath(): no symlink on the way and no escape.
func safePath(root, candidate string) (string, error) {
	rootReal, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	absolute := filepath.Join(root, candidate)
	if filepath.IsAbs(candidate) {
		absolute = filepath.Clean(candidate)
	}
	lexical, err := filepath.Rel(rootReal, absolute)
	if err != nil || outside(lexical) {
		return "", fmt.Errorf("pack path escapes root: %s", candidate)
	}
	cursor := rootReal
	if lexical != "." {
		for _, segment := range strings.Split(lexical, string(filepath.Separator)) {
			if segment == "" {
				continue
			}
			cursor = filepath.Join(cursor, segment)
			info, err := os.Lstat(cursor)
			if err != nil {
				return "", err
			}
			if info.Mode()&fs.ModeSymlink != 0 {
				return "", fmt.Errorf("pack path cannot contain symlinks: %s", candidate)
			}
		}
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", err
	}
	physical, err := filepath.Rel(rootReal, resolved)
	if err != nil || outside(physical) {
		return "", fmt.Errorf("pack path resolves outside root: %s", candidate)
	}
	return resolved, nil
}

func readArtifactContent(path string) (any, string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}
	text := strings.ToValidUTF8(string(raw), "�")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	switch strings.ToLower(filepath.Ext(path)) {
	case ".json":
		content, err := decodeGeneric([]byte(text))
		if err != nil {
			return nil, "", err
		}
		h, err := CanonicalHash(content)
		return content, h, err
	case ".yaml", ".yml":
		content, err := parseYAML([]byte(text))
		if err != nil {
			return nil, "", fmt.Errorf("%s: %w", filepath.Base(path), err)
		}
		h, err := CanonicalHash(content)
		return content, h, err
	}
	return text, SHA256([]byte(text)), nil
}

func artifactIdentity(kind ArtifactKind, path string, content any) (string, string) {
	if m, ok := content.(map[string]any); ok {
		key, isKey := m["key"].(string)
		if !isKey {
			key = stableFileKey(kind, path)
		}
		ref, isRef := m["targetRef"].(string)
		if !isRef {
			ref = key
		}
		return key, ref
	}
	key := stableFileKey(kind, path)
	return key, key
}

func sortedEntries(dir string) ([]os.DirEntry, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(entries, func(a, b os.DirEntry) int { return localeCompare(a.Name(), b.Name()) })
	return entries, nil
}

func relTo(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return path
	}
	return filepath.ToSlash(rel)
}

func filesInDirectory(root, path string) ([]string, error) {
	directory, err := safePath(root, path)
	if err != nil {
		return nil, err
	}
	entries, err := sortedEntries(directory)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, e := range entries {
		if e.Type()&fs.ModeSymlink != 0 {
			return nil, fmt.Errorf("pack directory cannot contain symlinks: %s/%s", path, e.Name())
		}
		if !e.Type().IsRegular() {
			continue
		}
		files = append(files, relTo(root, filepath.Join(directory, e.Name())))
	}
	return files, nil
}

func artifactFromFile(root string, kind ArtifactKind, path string) (Artifact, error) {
	safe, err := safePath(root, path)
	if err != nil {
		return Artifact{}, err
	}
	content, hash, err := readArtifactContent(safe)
	if err != nil {
		return Artifact{}, err
	}
	if err := ValidateArtifactContent(kind, content, path); err != nil {
		return Artifact{}, err
	}
	key, ref := artifactIdentity(kind, path, content)
	return Artifact{Kind: kind, Key: key, TargetRef: ref, Path: relTo(root, safe), Hash: hash, Content: content}, nil
}

func sourceArtifacts(root, path string) ([]Artifact, error) {
	file, err := artifactFromFile(root, KindSource, path)
	if err != nil {
		return nil, err
	}
	list, ok := file.Record()["sources"].([]any)
	if !ok {
		return nil, fmt.Errorf("%s must contain a sources array", path)
	}
	out := make([]Artifact, 0, len(list))
	for i, s := range list {
		value, ok := s.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s source %d must be an object", path, i)
		}
		name, _ := value["name"].(string)
		if name == "" {
			return nil, fmt.Errorf("%s source %d requires name", path, i)
		}
		key, isKey := value["key"].(string)
		if !isKey {
			key = "source." + name
		}
		content := map[string]any{}
		for k, v := range value {
			if k != "key" {
				content[k] = v
			}
		}
		h, err := CanonicalHash(content)
		if err != nil {
			return nil, err
		}
		out = append(out, Artifact{Kind: KindSource, Key: key, TargetRef: name, Path: file.Path, Hash: h, Content: content})
	}
	return out, nil
}

func directoryArtifacts(root string, kind ArtifactKind, path *string) ([]Artifact, error) {
	if path == nil {
		return nil, nil
	}
	files, err := filesInDirectory(root, *path)
	if err != nil {
		return nil, err
	}
	allowed := []string{".yaml", ".yml"}
	if kind == KindSavedQuery {
		allowed = []string{".gql", ".graphql"}
	}
	for _, f := range files {
		if !slices.Contains(allowed, strings.ToLower(filepath.Ext(f))) {
			return nil, fmt.Errorf("unsupported %s artifact file: %s", kind, f)
		}
	}
	out := make([]Artifact, 0, len(files))
	for _, f := range files {
		a, err := artifactFromFile(root, kind, f)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

func skillArtifact(root, path string) (Artifact, error) {
	a, err := artifactFromFile(root, KindSkill, filepath.ToSlash(filepath.Join(path, "SKILL.md")))
	if err != nil {
		return Artifact{}, err
	}
	name := filepath.Base(path)
	a.Key, a.TargetRef = "skill."+name, name
	a.Hash, err = hashTree(root, path)
	return a, err
}

func hashTree(root, path string) (string, error) {
	directory, err := safePath(root, path)
	if err != nil {
		return "", err
	}
	entries, err := sortedEntries(directory)
	if err != nil {
		return "", err
	}
	values := []any{}
	for _, e := range entries {
		if e.Type()&fs.ModeSymlink != 0 {
			return "", fmt.Errorf("pack skill cannot contain symlinks: %s/%s", path, e.Name())
		}
		child := filepath.Join(directory, e.Name())
		childPath := relTo(root, child)
		switch {
		case e.IsDir():
			h, err := hashTree(root, childPath)
			if err != nil {
				return "", err
			}
			values = append(values, map[string]any{"path": childPath, "hash": h})
		case e.Type().IsRegular():
			if strings.ToLower(filepath.Ext(e.Name())) != ".md" {
				return "", fmt.Errorf("pack skills may contain Markdown only: %s", childPath)
			}
			_, h, err := readArtifactContent(child)
			if err != nil {
				return "", err
			}
			values = append(values, map[string]any{"path": childPath, "hash": h})
		}
	}
	return CanonicalHash(values)
}

// validateUnitInputs checks that each money field of a change takes its
// currency from a declared input.
func validateUnitInputs(artifacts []Artifact, m *Manifest) error {
	for _, a := range artifacts {
		if a.Kind != KindAction {
			continue
		}
		record, _ := a.Content.(map[string]any)
		adapter, _ := record["adapter"].(map[string]any)
		operations, _ := adapter["operations"].(map[string]any)
		for _, name := range slices.Sorted(maps.Keys(operations)) {
			op, _ := operations[name].(map[string]any)
			units, _ := op["units"].(map[string]any)
			money := false
			for _, field := range slices.Sorted(maps.Keys(units)) {
				unit, _ := units[field].(map[string]any)
				if key, ok := unit["currencyInput"].(string); ok && !m.InputDeclared(key) {
					return fmt.Errorf("action artifact %s: operations.%s.units.%s.currencyInput must name a declared input", a.Path, name, field)
				}
				if unit["unit"] == "date" && len(unit) > 1 {
					return fmt.Errorf("action artifact %s: operations.%s.units.%s: a date unit takes no other setting", a.Path, name, field)
				}
				by, _ := unit["unitBy"].(map[string]any)
				values, _ := by["values"].(map[string]any)
				money = money || unit["unit"] == "money" || slices.Contains(slices.Collect(maps.Values(values)), any("money"))
				lists, _ := unit["in"].([]any)
				for _, l := range lists {
					entry, _ := l.(map[string]any)
					if _, hasKey := entry["key"]; hasKey != (entry["codes"] != nil) {
						return fmt.Errorf("action artifact %s: operations.%s.units.%s.in: give key and codes together", a.Path, name, field)
					}
					labels, _ := entry["labels"].(map[string]any)
					baselines, _ := entry["baselines"].(map[string]any)
					none, _ := entry["none"].(map[string]any)
					if (len(labels) > 0 || len(none) > 0 || entry["clear"] != nil || len(baselines) > 0) && entry["key"] == nil {
						return fmt.Errorf("action artifact %s: operations.%s.units.%s.in: labels, none, clear and baselines need a key", a.Path, name, field)
					}
					codes, _ := entry["codes"].([]any)
					with, _ := entry["with"].(map[string]any)
					for _, code := range slices.Sorted(maps.Keys(with)) {
						if entry["key"] == nil || entry["clear"] == nil || !slices.Contains(codes, any(code)) {
							return fmt.Errorf("action artifact %s: operations.%s.units.%s.in: with.%s needs key, clear and a listed code", a.Path, name, field, code)
						}
					}
					for _, code := range slices.Sorted(maps.Keys(baselines)) {
						from, _ := baselines[code].(string)
						target, _ := units[from].(map[string]any)
						if !slices.Contains(codes, any(code)) || from == code || (target["unit"] != "money" && !slices.Contains(codes, any(from))) {
							return fmt.Errorf("action artifact %s: operations.%s.units.%s.in: baselines.%s must pair a listed code with another money field or code", a.Path, name, field, code)
						}
					}
				}
			}
			noMoney, _ := op["noMoney"].([]any)
			fieldLabels, _ := op["fieldLabels"].(map[string]any)
			for _, f := range slices.Sorted(maps.Keys(fieldLabels)) {
				if !slices.Contains(noMoney, any(f)) {
					return fmt.Errorf("action artifact %s: operations.%s.fieldLabels.%s must name a field in noMoney", a.Path, name, f)
				}
			}
			for _, f := range noMoney {
				field, _ := f.(string)
				leaf := field[strings.LastIndex(field, ".")+1:]
				_, whole := units[field]
				_, inner := units[leaf]
				if whole || inner {
					return fmt.Errorf("action artifact %s: operations.%s: the field %s is in units and in noMoney; a field cannot carry money and no money", a.Path, name, field)
				}
			}
			if _, strict := op["bodyFields"]; money && !strict {
				return fmt.Errorf("action artifact %s: operations.%s moves money, so it must list its bodyFields; core refuses any other body field", a.Path, name)
			}
		}
	}
	return nil
}

func validateReferences(artifacts []Artifact) error {
	sources, queries, workflows := map[string]bool{}, map[string]bool{}, map[string]bool{}
	apiSources := map[string]map[string]any{}
	tables := map[string]bool{}
	for _, a := range artifacts {
		switch a.Kind {
		case KindSource:
			sources[a.TargetRef] = true
			record, _ := a.Content.(map[string]any)
			if record["kind"] == "api" {
				apiSources[a.TargetRef] = record
			}
			allow, _ := record["allowlist"].(map[string]any)
			list, _ := allow["tables"].([]any)
			for _, t := range list {
				if name, ok := t.(string); ok {
					tables[name] = true
				}
			}
		case KindSavedQuery:
			base := filepath.Base(a.Path)
			queries[strings.TrimSuffix(base, filepath.Ext(base))] = true
		case KindWorkflow:
			workflows[a.Key] = true
		}
	}
	requireSource := func(a Artifact, v any) error {
		if !sources[jsString(v)] {
			return fmt.Errorf("%s artifact %s references missing source %s", a.Kind, a.Path, jsString(v))
		}
		return nil
	}
	requireQuery := func(a Artifact, v any) error {
		if !queries[jsString(v)] {
			return fmt.Errorf("%s artifact %s references missing saved query %s", a.Kind, a.Path, jsString(v))
		}
		return nil
	}
	for _, a := range artifacts {
		if a.Kind != KindRelationships && a.Kind != KindMetric && a.Kind != KindWatcher && a.Kind != KindAction {
			continue
		}
		record, ok := a.Content.(map[string]any)
		if !ok {
			return fmt.Errorf("%s artifact %s must be an object", a.Kind, a.Path)
		}
		var err error
		switch a.Kind {
		case KindRelationships:
			err = requireSource(a, record["source"])
		case KindMetric:
			exec, _ := record["execution"].(map[string]any)
			if err = requireSource(a, exec["source"]); err == nil {
				err = requireQuery(a, exec["query"])
			}
		case KindWatcher:
			if !workflows[jsString(record["workflow"])] {
				return fmt.Errorf("watcher artifact %s references missing workflow %s", a.Path, jsString(record["workflow"]))
			}
			err = requireQuery(a, record["query"])
		case KindAction:
			if IsCoreActionKind(jsString(record["kind"])) {
				return fmt.Errorf("action artifact %s uses the kind %s, which OpenNeko keeps for its own actions", a.Path, jsString(record["kind"]))
			}
			adapter, _ := record["adapter"].(map[string]any)
			if src, has := adapter["source"]; has {
				err = requireSource(a, src)
			}
			if adapter["kind"] == "changeset" && err == nil {
				source, api := apiSources[jsString(adapter["source"])]
				auth, _ := source["auth"].(map[string]any)
				in, _ := auth["key_in"].(string)
				keyName, _ := auth["key_name"].(string)
				switch {
				case !api:
					err = fmt.Errorf("action artifact %s writes to %s, which is not an API source; a pack writes only to API sources", a.Path, jsString(adapter["source"]))
				case auth["type"] != "bearer" && (auth["type"] != "api_key" || (in != "" && in != "header")):
					err = fmt.Errorf("action artifact %s writes to %s, which does not sign in with a bearer token or an API key in a header; a change needs one of them to read the record", a.Path, jsString(adapter["source"]))
				case auth["type"] == "api_key" && strings.TrimSpace(keyName) == "":
					err = fmt.Errorf("action artifact %s writes to %s, whose API key has no key_name; name the header that carries the key", a.Path, jsString(adapter["source"]))
				}
			}
			if receipt, ok := adapter["receipt"].(map[string]any); ok && err == nil {
				if rerr := CheckReceiptQuery(jsString(receipt["query"]), tables); rerr != nil {
					err = fmt.Errorf("action artifact %s receipt: %w", a.Path, rerr)
				}
			}
			for _, f := range []string{"preconditionQuery", "mutationQuery", "reconciliationQuery"} {
				if q, has := adapter[f]; has && err == nil {
					err = requireQuery(a, q)
				}
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func jsString(v any) string {
	switch t := v.(type) {
	case nil:
		return "undefined"
	case string:
		return t
	case float64:
		return numberText(t)
	case bool:
		if t {
			return "true"
		}
		return "false"
	case []any:
		parts := make([]string, len(t))
		for i, x := range t {
			if x != nil {
				parts[i] = jsString(x)
			}
		}
		return strings.Join(parts, ",")
	}
	return "[object Object]"
}

// RetiredFields names the fields of the pack that core no longer reads. An
// installed pack keeps loading with them; a new pack must leave them out.
func (b *Bundle) RetiredFields() []string {
	var out []string
	for _, f := range b.Manifest.Retired {
		out = append(out, "pack.yaml "+f)
	}
	for _, a := range b.Artifacts {
		if _, has := a.Record()["activation"]; has && (a.Kind == KindWorkflow || a.Kind == KindWatcher) {
			out = append(out, a.Path+" activation")
		}
	}
	return out
}

// LoadBundle is loadSolutionPack().
func LoadBundle(rootInput string) (*Bundle, error) {
	root, err := filepath.EvalSymlinks(rootInput)
	if err != nil {
		return nil, err
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	manifestPath, err := safePath(root, "pack.yaml")
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return nil, err
	}
	parsed, err := parseYAML(raw)
	if err != nil {
		return nil, fmt.Errorf("pack.yaml: %w", err)
	}
	manifest, err := ParseManifest(parsed)
	if err != nil {
		return nil, err
	}
	manifest.Health.ReadinessKeys = readinessKeys(raw)
	gj := manifest.Artifacts.GraphJin
	art := manifest.Artifacts
	var targets []string
	if gj != nil {
		targets = append(targets, gj.Sources, gj.Relationships)
		targets = append(targets, gj.Specs...)
		if gj.SavedQueries != nil {
			targets = append(targets, *gj.SavedQueries)
		}
	}
	for _, p := range []*string{art.Metrics, art.Workflows, art.Watchers, art.Actions, art.Policies} {
		if p != nil {
			targets = append(targets, *p)
		}
	}
	targets = append(targets, art.Skills...)
	for _, p := range targets {
		if _, err := safePath(root, p); err != nil {
			return nil, err
		}
	}

	var artifacts []Artifact
	add := func(list []Artifact, err error) error {
		artifacts = append(artifacts, list...)
		return err
	}
	if gj != nil {
		if err := add(sourceArtifacts(root, gj.Sources)); err != nil {
			return nil, err
		}
		rel, err := artifactFromFile(root, KindRelationships, gj.Relationships)
		if err != nil {
			return nil, err
		}
		artifacts = append(artifacts, rel)
		for _, spec := range gj.Specs {
			a, err := artifactFromFile(root, KindSpec, spec)
			if err != nil {
				return nil, err
			}
			artifacts = append(artifacts, a)
		}
		if err := add(directoryArtifacts(root, KindSavedQuery, gj.SavedQueries)); err != nil {
			return nil, err
		}
	}
	for _, d := range []struct {
		kind ArtifactKind
		path *string
	}{{KindMetric, art.Metrics}, {KindWorkflow, art.Workflows}, {KindWatcher, art.Watchers}, {KindAction, art.Actions}, {KindPolicy, art.Policies}} {
		if err := add(directoryArtifacts(root, d.kind, d.path)); err != nil {
			return nil, err
		}
	}
	for _, s := range art.Skills {
		a, err := skillArtifact(root, s)
		if err != nil {
			return nil, err
		}
		artifacts = append(artifacts, a)
	}

	identities, targetsSeen := map[string]bool{}, map[string]bool{}
	for _, a := range artifacts {
		id, target := string(a.Kind)+":"+a.Key, string(a.Kind)+":"+a.TargetRef
		if identities[id] {
			return nil, fmt.Errorf("duplicate artifact key: %s", id)
		}
		if targetsSeen[target] {
			return nil, fmt.Errorf("duplicate artifact target: %s", target)
		}
		identities[id], targetsSeen[target] = true, true
	}
	if err := validateReferences(artifacts); err != nil {
		return nil, err
	}
	if err := validateUnitInputs(artifacts, manifest); err != nil {
		return nil, err
	}
	slices.SortStableFunc(artifacts, func(a, b Artifact) int {
		return localeCompare(string(a.Kind)+":"+a.Key, string(b.Kind)+":"+b.Key)
	})
	manifestHash, err := CanonicalHash(manifest.Normalized())
	if err != nil {
		return nil, err
	}
	summary := make([]any, len(artifacts))
	for i, a := range artifacts {
		summary[i] = map[string]any{"kind": string(a.Kind), "key": a.Key, "targetRef": a.TargetRef, "hash": a.Hash}
	}
	hashed := map[string]any{"manifest": manifestHash, "artifacts": summary}
	var controls *Controls
	if manifest.Controls != nil {
		if controls, err = loadControls(root, *manifest.Controls, manifest, artifacts); err != nil {
			return nil, err
		}
		hashed["controls"] = controls.hash
	}
	var probes *Probes
	if manifest.Probes != nil {
		if probes, err = loadProbes(root, *manifest.Probes, manifest, artifacts); err != nil {
			return nil, err
		}
		hashed["probes"] = probes.hash
	}
	var page *Page
	if manifest.Management != nil {
		if page, err = loadPage(root, manifest.Management.Page, controls); err != nil {
			return nil, err
		}
		hashed["page"] = page.hash
	}
	bundleHash, err := CanonicalHash(hashed)
	if err != nil {
		return nil, err
	}
	return &Bundle{Root: root, Manifest: manifest, ManifestHash: manifestHash, BundleHash: bundleHash, Artifacts: artifacts, Controls: controls, Probes: probes, Page: page}, nil
}
