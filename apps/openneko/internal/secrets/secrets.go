package secrets

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"sort"

	"github.com/open-neko/neko/apps/openneko/internal/config"
)

const StoreFilename = "secrets.json"

// OperatorsKey is the worker-owned per-operator credential section. The
// CLI never parses it; Write preserves it (and any other section it
// doesn't own) byte-for-byte to avoid the dual-writer clobber.
const OperatorsKey = "_operators"

type Store map[string]map[string]string

func Path(overrideDir string) string {
	return filepath.Join(config.Dir(overrideDir), StoreFilename)
}

func Read(overrideDir string) (Store, error) {
	return ReadVia(Current(), overrideDir)
}

// ReadVia reads the store from one backend.
func ReadVia(b Backend, overrideDir string) (Store, error) {
	raw, err := b.Load(overrideDir)
	if err != nil {
		return nil, err
	}
	return parse(overrideDir, raw)
}

func parse(overrideDir string, raw []byte) (Store, error) {
	out := Store{}
	if len(raw) == 0 {
		return out, nil
	}
	var parsed map[string]map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("secrets store at %s is invalid JSON: %w", Path(overrideDir), err)
	}
	for pkg, env := range parsed {
		if pkg == OperatorsKey {
			continue
		}
		m := map[string]string{}
		for k, v := range env {
			if s, ok := v.(string); ok {
				plain, err := config.MaybeDecryptValue(overrideDir, s)
				if err != nil {
					return nil, fmt.Errorf("secrets store %s/%s: %w", pkg, k, err)
				}
				m[k] = plain
			}
		}
		out[pkg] = m
	}
	return out, nil
}

// LoadRaw returns the whole document, with the operator sections; nil when
// there is none.
func LoadRaw(overrideDir string) ([]byte, error) { return Current().Load(overrideDir) }

// Stamp changes each time the store changes.
func Stamp(overrideDir string) string { return Current().Stamp(overrideDir) }

func ReadSoft(overrideDir string, warn func(string)) Store {
	s, err := Read(overrideDir)
	if err != nil {
		if warn != nil {
			warn(fmt.Sprintf("secrets store unreadable; treating as empty: %v", err))
		}
		return Store{}
	}
	return s
}

func Write(store Store, overrideDir string) error {
	return Current().Update(overrideDir, func(current []byte) ([]byte, error) {
		return render(store, overrideDir, current)
	})
}

// Change runs change on the current store and saves its result while no
// other writer can change the store. A nil result saves nothing.
func Change(overrideDir string, change func(Store) (Store, error)) error {
	return ChangeVia(Current(), overrideDir, change)
}

// ChangeVia is Change on one backend.
func ChangeVia(b Backend, overrideDir string, change func(Store) (Store, error)) error {
	return b.Update(overrideDir, func(current []byte) ([]byte, error) {
		store, err := parse(overrideDir, current)
		if err != nil {
			return nil, err
		}
		next, err := change(store)
		if err != nil || next == nil {
			return nil, err
		}
		return render(next, overrideDir, current)
	})
}

// ErrInvalidDocument is the error of ChangeRaw on a document that is not
// valid JSON. ChangeRaw then saves nothing.
var ErrInvalidDocument = errors.New("the saved settings are not valid JSON")

// ChangeRaw runs change on the top sections of the whole document, with the
// operator sections, and saves the result when change reports a change.
func ChangeRaw(overrideDir string, change func(full map[string]json.RawMessage) (bool, error)) error {
	return Current().Update(overrideDir, func(current []byte) ([]byte, error) {
		full := map[string]json.RawMessage{}
		if len(current) > 0 && json.Unmarshal(current, &full) != nil {
			return nil, fmt.Errorf("%w: %s", ErrInvalidDocument, Path(overrideDir))
		}
		changed, err := change(full)
		if err != nil || !changed {
			return nil, err
		}
		out, err := json.MarshalIndent(full, "", "  ")
		if err != nil {
			return nil, err
		}
		return append(out, '\n'), nil
	})
}

// Render is the document that holds store in place of the CLI-owned sections
// of current. It keeps the other sections of current.
func Render(store Store, overrideDir string, current []byte) ([]byte, error) {
	return render(store, overrideDir, current)
}

func render(store Store, overrideDir string, current []byte) ([]byte, error) {
	preserved := map[string]json.RawMessage{}
	if len(current) > 0 {
		var full map[string]json.RawMessage
		if jsonErr := json.Unmarshal(current, &full); jsonErr == nil {
			for k, v := range full {
				if k == OperatorsKey || !isAllStringObject(v) {
					preserved[k] = v
				}
			}
		}
	}

	pkgs := make([]string, 0, len(store))
	for k := range store {
		if _, taken := preserved[k]; taken {
			return nil, fmt.Errorf("secrets store section %q is not CLI-owned", k)
		}
		pkgs = append(pkgs, k)
	}
	sort.Strings(pkgs)
	preservedKeys := make([]string, 0, len(preserved))
	for k := range preserved {
		preservedKeys = append(preservedKeys, k)
	}
	sort.Strings(preservedKeys)

	var buf bytes.Buffer
	buf.WriteString("{")
	wrote := 0
	for _, pkg := range pkgs {
		if wrote > 0 {
			buf.WriteString(",")
		}
		wrote++
		buf.WriteString("\n  ")
		writeQuoted(&buf, pkg)
		buf.WriteString(": {")
		inner := store[pkg]
		keys := make([]string, 0, len(inner))
		for k := range inner {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for j, k := range keys {
			if j > 0 {
				buf.WriteString(",")
			}
			buf.WriteString("\n    ")
			writeQuoted(&buf, k)
			buf.WriteString(": ")
			enc, err := config.EncryptValue(overrideDir, inner[k])
			if err != nil {
				return nil, fmt.Errorf("encrypt %s/%s: %w", pkg, k, err)
			}
			writeQuoted(&buf, enc)
		}
		if len(keys) > 0 {
			buf.WriteString("\n  ")
		}
		buf.WriteString("}")
	}
	for _, k := range preservedKeys {
		if wrote > 0 {
			buf.WriteString(",")
		}
		wrote++
		buf.WriteString("\n  ")
		writeQuoted(&buf, k)
		buf.WriteString(": ")
		var indented bytes.Buffer
		if err := json.Indent(&indented, preserved[k], "  ", "  "); err == nil {
			buf.Write(indented.Bytes())
		} else {
			buf.Write(preserved[k])
		}
	}
	if wrote > 0 {
		buf.WriteString("\n")
	}
	buf.WriteString("}\n")
	return buf.Bytes(), nil
}

// isAllStringObject reports whether a raw JSON value is an object whose
// values are all strings — the shape of a CLI-owned env section.
func isAllStringObject(raw json.RawMessage) bool {
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return false
	}
	for _, v := range obj {
		if _, ok := v.(string); !ok {
			return false
		}
	}
	return true
}

func writeQuoted(buf *bytes.Buffer, s string) {
	b, _ := json.Marshal(s)
	buf.Write(b)
}

var envKeyRX = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

func IsValidEnvKey(key string) bool {
	return envKeyRX.MatchString(key)
}

func Set(store Store, plugin, key, value string) (Store, error) {
	if !IsValidEnvKey(key) {
		return nil, fmt.Errorf(`env key %q must be UPPER_SNAKE_CASE`, key)
	}
	if store == nil {
		store = Store{}
	}
	existing := store[plugin]
	next := make(map[string]string, len(existing)+1)
	maps.Copy(next, existing)
	next[key] = value
	out := Store{}
	for p, m := range store {
		if p == plugin {
			continue
		}
		out[p] = m
	}
	out[plugin] = next
	return out, nil
}

func Unset(store Store, plugin, key string) (Store, bool) {
	existing, ok := store[plugin]
	if !ok {
		return store, false
	}
	if _, ok := existing[key]; !ok {
		return store, false
	}
	next := map[string]string{}
	for k, v := range existing {
		if k == key {
			continue
		}
		next[k] = v
	}
	out := Store{}
	for p, m := range store {
		if p == plugin {
			continue
		}
		out[p] = m
	}
	if len(next) > 0 {
		out[plugin] = next
	}
	return out, true
}

func ListKeysForSection(store Store, section string) []string {
	keys := make([]string, 0, len(store[section]))
	for k := range store[section] {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func AllValues(store Store) []string {
	set := map[string]struct{}{}
	for _, env := range store {
		for _, v := range env {
			if v != "" {
				set[v] = struct{}{}
			}
		}
	}
	out := make([]string, 0, len(set))
	for v := range set {
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

// AllValuesFull is allSecretValuesFull() in packages/secrets: every value of
// the env sections and every string inside an operator credential's tokens.
func AllValuesFull(overrideDir string) ([]string, error) {
	raw, err := LoadRaw(overrideDir)
	if err != nil {
		return nil, err
	}
	store, err := parse(overrideDir, raw)
	if err != nil {
		return nil, err
	}
	set := map[string]struct{}{}
	for _, v := range AllValues(store) {
		set[v] = struct{}{}
	}
	var parsed struct {
		Operators map[string]map[string]json.RawMessage `json:"_operators"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &parsed); err != nil {
			parsed.Operators = nil
		}
	}
	for _, connectors := range parsed.Operators {
		for _, cred := range connectors {
			collectTokenStrings(overrideDir, cred, set)
		}
	}
	out := make([]string, 0, len(set))
	for v := range set {
		out = append(out, v)
	}
	sort.Strings(out)
	return out, nil
}

func collectTokenStrings(overrideDir string, cred json.RawMessage, set map[string]struct{}) {
	var sealed string
	if json.Unmarshal(cred, &sealed) == nil {
		plain, err := config.MaybeDecryptValue(overrideDir, sealed)
		if err != nil {
			return
		}
		cred = json.RawMessage(plain)
	}
	var obj struct {
		Tokens      map[string]any `json:"tokens"`
		ConnectedAt *string        `json:"connectedAt"`
	}
	if json.Unmarshal(cred, &obj) != nil || obj.Tokens == nil || obj.ConnectedAt == nil {
		return
	}
	var walk func(any)
	walk = func(v any) {
		switch t := v.(type) {
		case string:
			if t != "" {
				set[t] = struct{}{}
			}
		case []any:
			for _, item := range t {
				walk(item)
			}
		case map[string]any:
			for _, item := range t {
				walk(item)
			}
		}
	}
	walk(obj.Tokens)
}
