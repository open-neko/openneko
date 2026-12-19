package webfront

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/formatter"
	"github.com/vektah/gqlparser/v2/gqlerror"
	"github.com/vektah/gqlparser/v2/parser"

	"github.com/open-neko/neko/apps/openneko/internal/packs"
)

var (
	packTemplate       = regexp.MustCompile(`^\{\{([^}]+)}}$`)
	packHTTPToken      = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]{1,128}$")
	packSecretRef      = regexp.MustCompile(`^\{\{secret\.[a-z][a-z0-9_.-]+}}$`)
	graphqlName        = regexp.MustCompile(`^[_A-Za-z][_0-9A-Za-z]*$`)
	packTableName      = regexp.MustCompile(`^[A-Za-z0-9_]+(?:\.[A-Za-z0-9_]+)?$`)
	packReadinessKnown = []string{"db-connect", "db-read-only", "graphjin-reload", "analytics-smoke", "queries"}
	packSourceAllowed  = []string{"name", "kind", "type", "host", "port", "dbname", "user", "password", "base_url", "openapi", "auth", "read_only", "capabilities", "operations",
		"analytics_mode", "table_prefix", "allowlist", "blocklist", "extra_specs", "executor"}
)

// ianaTimezone is new Intl.DateTimeFormat("en", { timeZone }) not throwing.
func ianaTimezone(name string) bool {
	if name == "" || name == "Local" {
		return false
	}
	_, err := time.LoadLocation(name)
	return err == nil
}

func packValue(value any, inputs map[string]any, secrets map[string]string) (any, error) {
	switch t := value.(type) {
	case string:
		m := packTemplate.FindStringSubmatch(t)
		if m == nil {
			if strings.Contains(t, "{{") {
				return nil, errors.New("pack templates must occupy the complete value")
			}
			return t, nil
		}
		key := strings.TrimSpace(m[1])
		var resolved any
		var ok bool
		if name, isSecret := strings.CutPrefix(key, "secret."); isSecret {
			resolved, ok = secrets[name]
		} else {
			resolved, ok = inputs[key]
		}
		if !ok {
			return nil, fmt.Errorf("missing pack template input %s", key)
		}
		return resolved, nil
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			v, err := packValue(item, inputs, secrets)
			if err != nil {
				return nil, err
			}
			out[i] = v
		}
		return out, nil
	case map[string]any:
		out := make(map[string]any, len(t))
		for _, k := range sortedKeys(t) {
			v, err := packValue(t[k], inputs, secrets)
			if err != nil {
				return nil, err
			}
			out[k] = v
		}
		return out, nil
	}
	return value, nil
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// packVariablesCheck is packVariables() for its errors only.
func packVariablesCheck(value any, inputs map[string]any) error {
	if value == nil {
		return nil
	}
	definition, err := packValue(value, inputs, nil)
	if err != nil {
		return err
	}
	_, err = resolveWatcherVariables(jsValueOf(definition), time.Now())
	return err
}

func packAPIAuthCheck(auth any) error {
	m, _ := auth.(map[string]any)
	only := func(keys ...string) bool {
		for k := range m {
			if !slices.Contains(keys, k) {
				return false
			}
		}
		return true
	}
	if _, ok := m["token"].(string); ok && m["type"] == "bearer" && only("type", "token") {
		return nil
	}
	name, nameOK := m["key_name"].(string)
	_, valueOK := m["key_value"].(string)
	in, hasIn := m["key_in"]
	if m["type"] == "api_key" && valueOK && nameOK && packHTTPToken.MatchString(name) && (!hasIn || in == "header" || in == "query") && only("type", "key_name", "key_value", "key_in") {
		return nil
	}
	return errors.New("custom API sources support bearer or api_key authentication only")
}

func specMethods(spec *packs.Artifact) map[string]string {
	methods := map[string]string{}
	if spec == nil {
		return methods
	}
	paths, _ := spec.Record()["paths"].(map[string]any)
	for _, p := range sortedKeys(paths) {
		ops, _ := paths[p].(map[string]any)
		for _, method := range sortedKeys(ops) {
			if op, ok := ops[method].(map[string]any); ok {
				if id, ok := op["operationId"].(string); ok {
					methods[id] = strings.ToLower(method)
				}
			}
		}
	}
	return methods
}

func findSpec(bundle *packs.Bundle, openapi any) *packs.Artifact {
	for i := range bundle.Artifacts {
		if a := &bundle.Artifacts[i]; a.Kind == packs.KindSpec && a.Path == packString(openapi) {
			return a
		}
	}
	return nil
}

func hasArtifact(bundle *packs.Bundle, match func(packs.Artifact) bool) bool {
	return slices.ContainsFunc(bundle.Artifacts, match)
}

type packExposure struct {
	mutation, as string
	class        float64
}

// declarativePackChecks runs the checks of declarativeGraphjinUpdate() with
// no retired sources, no API documents and authenticated callers.
func declarativePackChecks(bundle *packs.Bundle, inputs map[string]any, secrets map[string]string, bindings map[string]string) error {
	secrets = packTemplateSecrets(bundle, secrets)
	h := bundle.Manifest.Health
	known := append(slices.Clone(packReadinessKnown), bundle.Probes.CheckIDs()...)
	var checks []string
	for _, k := range h.ReadinessKeys {
		checks = append(checks, h.Readiness[k]...)
	}
	for _, check := range checks {
		if slices.Contains([]string{"db-connect", "analytics-smoke", "queries"}, check) &&
			!hasArtifact(bundle, func(a packs.Artifact) bool { return a.Kind == packs.KindSavedQuery }) {
			return fmt.Errorf("%s requires a saved query", check)
		}
		if bundle.Manifest.Artifacts.GraphJin == nil {
			return fmt.Errorf("%s requires DeepORG artifacts", check)
		}
		if !slices.Contains(known, check) {
			return fmt.Errorf("unsupported pack readiness check %s", check)
		}
		if strings.HasPrefix(check, "db-") && !hasArtifact(bundle, func(a packs.Artifact) bool {
			return a.Kind == packs.KindSource && a.Record()["kind"] == "database"
		}) {
			return fmt.Errorf("%s requires a database source", check)
		}
	}
	for _, art := range bundle.Artifacts {
		value := art.Record()
		switch art.Kind {
		case packs.KindMetric, packs.KindWatcher:
			variables := value["variables"]
			if art.Kind == packs.KindMetric {
				execution, _ := value["execution"].(map[string]any)
				variables = execution["variables"]
			}
			if err := packVariablesCheck(variables, inputs); err != nil {
				return err
			}
			signals, _ := value["readinessSignals"].([]any)
			for _, s := range signals {
				if _, ok := h.Readiness[packString(s)]; !ok {
					return fmt.Errorf("unknown pack readiness signal %s", packString(s))
				}
			}
		case packs.KindWorkflow:
			if schedule, ok := value["schedule"].(map[string]any); ok {
				key := packString(schedule["timezoneInput"])
				timezone := inputs[key]
				if timezone == nil && bundle.Manifest.InputDeclared(key) {
					timezone = "UTC"
				}
				if timezone == nil {
					timezone = key
				}
				if !ianaTimezone(packString(timezone)) {
					return fmt.Errorf("workflow %s timezone must resolve to an IANA timezone", art.Key)
				}
			}
		case packs.KindSavedQuery:
			if _, err := readPackQuery(packString(art.Content)); err != nil {
				return err
			}
		case packs.KindSpec:
			if err := localRefs(art.Content); err != nil {
				return err
			}
		}
	}

	if _, err := packExposures(bundle); err != nil {
		return err
	}
	if bundle.Probes != nil {
		for _, c := range bundle.Probes.Canaries {
			if _, err := readPackQuery(c.Query); err != nil {
				return fmt.Errorf("canary %s: %w", c.ID, err)
			}
		}
	}

	for _, art := range bundle.Artifacts {
		if art.Kind != packs.KindSource {
			continue
		}
		authored := art.Record()
		for _, k := range sortedKeys(authored) {
			if !slices.Contains(packSourceAllowed, k) {
				return fmt.Errorf("unsupported custom source property %s", k)
			}
		}
		if bindings[art.Key] != "" {
			for k := range authored {
				if k != "name" && k != "kind" && k != "read_only" {
					return errors.New("a source binding cannot also declare connection settings")
				}
			}
			continue
		}
		auth, _ := authored["auth"].(map[string]any)
		for _, field := range []struct {
			m   map[string]any
			key string
		}{{authored, "password"}, {auth, "token"}, {auth, "key_value"}} {
			v, ok := field.m[field.key]
			if !ok {
				continue
			}
			if s, isString := v.(string); !isString || !packSecretRef.MatchString(s) {
				return errors.New("pack credentials must use declared secret references")
			}
		}
		withAuth := authored
		for _, c := range bundle.Manifest.OAuth {
			if c.Scope == "user" && auth != nil && auth["token"] == "{{secret."+c.AccessToken+"}}" {
				bound := map[string]any{}
				for k, v := range auth {
					bound[k] = v
				}
				bound["token"] = "request-bound"
				withAuth = map[string]any{}
				for k, v := range authored {
					withAuth[k] = v
				}
				withAuth["auth"] = bound
				break
			}
		}
		resolved, err := packValue(withAuth, inputs, secrets)
		if err != nil {
			return err
		}
		source := resolved.(map[string]any)
		if source["kind"] == "database" {
			if source["read_only"] == false {
				return errors.New("custom pack database sources must be read-only")
			}
			if !packTruthy(source["host"]) || !packTruthy(source["dbname"]) || !packTruthy(source["type"]) {
				return errors.New("database source requires an explicit connection; select an existing-source binding for a source without connection settings")
			}
			if !slices.Contains([]string{"postgres", "mysql", "mariadb"}, packString(source["type"])) {
				return errors.New("unsupported database type")
			}
			if err := packHostRefused(packString(source["host"]), packHostFromAdmin(bundle, authored, "host", inputs)); err != nil {
				return err
			}
			if err := packTableLimitsCheck(source); err != nil {
				return err
			}
			continue
		}
		if err := packExtraSpecsCheck(bundle, source); err != nil {
			return err
		}
		if _, err := packSourceExecutor(source); err != nil {
			return err
		}
		if findSpec(bundle, source["openapi"]) == nil {
			return fmt.Errorf("API source %s must reference a bundled OpenAPI spec", packString(source["name"]))
		}
		base, err := url.Parse(packString(source["base_url"]))
		if err != nil || base.Scheme == "" || (base.Host == "" && base.Opaque == "") {
			return errors.New("Invalid URL")
		}
		if base.Scheme != "http" && base.Scheme != "https" || base.User != nil && (base.User.Username() != "" || hasPassword(base.User)) {
			return errors.New("API base URL must be HTTP(S) without credentials")
		}
		if err := packServiceAddressRefused(base, packHostFromAdmin(bundle, authored, "base_url", inputs)); err != nil {
			return err
		}
		if a, ok := source["auth"]; ok && a != nil {
			if err := packAPIAuthCheck(a); err != nil {
				return err
			}
		}
		requested, hasCaps := source["capabilities"].(map[string]any)
		if _, present := source["capabilities"]; present && source["capabilities"] != nil {
			bad := !hasCaps
			for k, v := range requested {
				if _, isBool := v.(bool); !isBool || !slices.Contains([]string{"api.read", "api.write", "api.delete"}, k) {
					bad = true
				}
			}
			if bad {
				return errors.New("custom API source capabilities must be boolean api.read, api.write, or api.delete values")
			}
		}
		write, remove := requested["api.write"] == true, requested["api.delete"] == true
		if (write || remove) && source["read_only"] != false {
			return errors.New("custom API sources requesting write or delete capability must set read_only to false")
		}
		if source["read_only"] == false && !write && !remove {
			return errors.New("custom API sources may set read_only to false only when requesting write or delete capability")
		}
	}
	return nil
}

// packExposures is the operation exposure of each API source: the read
// overrides and the mutations its actions declare.
func packExposures(bundle *packs.Bundle) (map[string]map[string]packExposure, error) {
	exposures := map[string]map[string]packExposure{}
	for _, art := range bundle.Artifacts {
		source := art.Record()
		ops, declared := source["operations"]
		if art.Kind != packs.KindSource || source["kind"] != "api" || !declared {
			continue
		}
		name := packString(source["name"])
		overrides, ok := ops.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("API source %s operations must be an object", name)
		}
		spec := findSpec(bundle, source["openapi"])
		if spec == nil {
			return nil, fmt.Errorf("API source %s must reference a bundled OpenAPI spec", name)
		}
		methods := specMethods(spec)
		own := map[string]packExposure{}
		for _, id := range sortedKeys(overrides) {
			override, ok := overrides[id].(map[string]any)
			if !ok {
				return nil, fmt.Errorf("API operation %s override must be an object", id)
			}
			if methods[id] != "get" {
				return nil, fmt.Errorf("API read override %s must reference a GET operation", id)
			}
			if len(override) != 1 || override["expose_top_level"] != true {
				return nil, fmt.Errorf("API read override %s may only set expose_top_level: true", id)
			}
			own[id] = packExposure{}
		}
		exposures[name] = own
	}
	for _, art := range bundle.Artifacts {
		if art.Kind != packs.KindAction {
			continue
		}
		adapter, _ := art.Record()["adapter"].(map[string]any)
		sourceName := packString(adapter["source"])
		var source map[string]any
		for _, s := range bundle.Artifacts {
			if s.Kind == packs.KindSource && packString(s.Record()["name"]) == sourceName {
				source = s.Record()
				break
			}
		}
		if adapter["kind"] != "graphjin_api_operation" {
			if _, listed := adapter["operations"].(map[string]any); !listed || source == nil || source["kind"] != "api" {
				continue
			}
		}
		if source == nil {
			return nil, fmt.Errorf("action %s references missing API source %s", art.Key, sourceName)
		}
		executor, err := packSourceExecutor(source)
		if err != nil {
			return nil, err
		}
		openapi := packString(source["openapi"])
		sourceSpec := strings.TrimSuffix(path.Base(openapi), path.Ext(openapi))
		specName := sourceSpec
		if v, ok := adapter["spec"]; ok {
			specName = packString(v)
		}
		if specName != sourceSpec {
			return nil, fmt.Errorf("action %s references spec %s outside source %s", art.Key, specName, sourceName)
		}
		methods := specMethods(findSpec(bundle, source["openapi"]))
		declared, ok := adapter["operations"].(map[string]any)
		if !ok {
			declared = map[string]any{"default": adapter}
		}
		own := exposures[sourceName]
		if own == nil {
			own = map[string]packExposure{}
		}
		for _, k := range sortedKeys(declared) {
			op, ok := declared[k].(map[string]any)
			if !ok {
				continue
			}
			id, root := "", ""
			if v, ok := op["operationId"]; ok && v != nil {
				id = packString(v)
			}
			if v, ok := op["mutationRoot"]; ok && v != nil {
				root = packString(v)
			}
			if id == "" || !graphqlName.MatchString(root) {
				return nil, fmt.Errorf("action %s has an invalid DeepORG API operation", art.Key)
			}
			method, ok := methods[id]
			if !ok {
				return nil, fmt.Errorf("action %s references missing OpenAPI operation %s", art.Key, id)
			}
			if method == "get" {
				return nil, fmt.Errorf("action %s cannot expose read operation %s as a mutation", art.Key, id)
			}
			exposure := packExposure{mutation: "yes", as: root}
			if executor != nil {
				as, ok := strings.CutPrefix(root, executor.rootPrefix)
				if !ok || as == "" {
					return nil, fmt.Errorf("action %s has an invalid DeepORG API operation", art.Key)
				}
				exposure.as, exposure.class = as, jsValueNumber(op["defaultClass"])
			}
			if current, ok := own[id]; ok && current != exposure {
				return nil, fmt.Errorf("API operation %s has conflicting action exposure", id)
			}
			own[id] = exposure
		}
		exposures[sourceName] = own
	}
	return exposures, nil
}

func packTableLimitsCheck(source map[string]any) error {
	for _, key := range []string{"allowlist", "blocklist"} {
		raw, ok := source[key]
		if !ok {
			continue
		}
		block, _ := raw.(map[string]any)
		if block == nil {
			return fmt.Errorf("%s must hold tables and columns lists", key)
		}
		for k, v := range block {
			list, isList := v.([]any)
			if k != "tables" && (k != "columns" || key != "blocklist") && (k != "probe_tables" || key != "allowlist") || !isList {
				return fmt.Errorf("unsupported %s property %s", key, k)
			}
			for _, item := range list {
				if text, _ := item.(string); !packTableName.MatchString(text) {
					return fmt.Errorf("%s holds an invalid name", key)
				}
			}
		}
	}
	if _, has := source["blocklist"]; has && packSourceLimitsOf(source) == nil {
		return errors.New("a database source with a blocklist must also declare its allowed tables")
	}
	if prefix, has := source["table_prefix"]; has && !tablePrefixText.MatchString(packString(prefix)) {
		return errors.New("the table prefix may contain letters, numbers, and underscores only")
	}
	return nil
}

func packExtraSpecsCheck(bundle *packs.Bundle, source map[string]any) error {
	raw, ok := source["extra_specs"]
	if !ok {
		return nil
	}
	list, _ := raw.([]any)
	for _, item := range list {
		entry, _ := item.(map[string]any)
		spec := findSpec(bundle, entry["openapi"])
		if spec == nil {
			return fmt.Errorf("API source %s must reference bundled OpenAPI specs", packString(source["name"]))
		}
		methods := specMethods(spec)
		hidden, _ := entry["hidden_operations"].([]any)
		for k := range entry {
			if k != "openapi" && k != "hidden_operations" {
				return fmt.Errorf("unsupported extra spec property %s", k)
			}
		}
		for _, h := range hidden {
			if _, ok := methods[packString(h)]; !ok {
				return fmt.Errorf("API source %s hides missing operation %s", packString(source["name"]), packString(h))
			}
		}
	}
	if list == nil {
		return errors.New("extra_specs must be a list")
	}
	return nil
}

type packExecutorRole struct {
	name, comment string
	classes       []float64
}

// packExecutor is the executor block of an API source: the roles that may
// run its operations, and the prefix that DeepORG puts on each operation root.
type packExecutor struct {
	rootPrefix string
	roles      []packExecutorRole
}

func packSourceExecutor(source map[string]any) (*packExecutor, error) {
	raw, ok := source["executor"]
	if !ok {
		return nil, nil
	}
	block, _ := raw.(map[string]any)
	roles, _ := block["roles"].([]any)
	prefix, _ := block["root_prefix"].(string)
	if block == nil || len(roles) == 0 || !graphqlName.MatchString(prefix) {
		return nil, fmt.Errorf("API source %s executor needs roles and a valid root_prefix", packString(source["name"]))
	}
	out := &packExecutor{rootPrefix: prefix}
	for k := range block {
		if k != "roles" && k != "root_prefix" {
			return nil, fmt.Errorf("unsupported executor property %s", k)
		}
	}
	for _, r := range roles {
		role, _ := r.(map[string]any)
		name, _ := role["name"].(string)
		comment, _ := role["comment"].(string)
		if !graphqlName.MatchString(name) || comment == "" {
			return nil, fmt.Errorf("API source %s executor roles need a name and a comment", packString(source["name"]))
		}
		entry := packExecutorRole{name: name, comment: comment}
		classes, _ := role["classes"].([]any)
		for _, c := range classes {
			entry.classes = append(entry.classes, jsValueNumber(c))
		}
		out.roles = append(out.roles, entry)
	}
	return out, nil
}

// rolesFor lists the roles that may run an operation of the risk class. A
// role with no classes may run every class.
func (e *packExecutor) rolesFor(class float64) []any {
	out := []any{}
	for _, r := range e.roles {
		if len(r.classes) == 0 || slices.Contains(r.classes, class) {
			out = append(out, r.name)
		}
	}
	return out
}

func hasPassword(u *url.Userinfo) bool {
	p, ok := u.Password()
	return ok && p != ""
}

func localRefs(value any) error {
	switch t := value.(type) {
	case map[string]any:
		for _, k := range sortedKeys(t) {
			if k == "$ref" {
				if s, ok := t[k].(string); !ok || !strings.HasPrefix(s, "#/") {
					return errors.New("pack OpenAPI references must be local")
				}
			}
			if err := localRefs(t[k]); err != nil {
				return err
			}
		}
	case []any:
		for _, item := range t {
			if err := localRefs(item); err != nil {
				return err
			}
		}
	}
	return nil
}

// readPackQuery is readQuery(): one query operation, plus fragments.
func readPackQuery(query string) (*ast.QueryDocument, error) {
	doc, err := parser.ParseQuery(&ast.Source{Input: query})
	if err != nil {
		var gqlErr *gqlerror.Error
		if errors.As(err, &gqlErr) {
			return nil, fmt.Errorf("Syntax Error: %s.", strings.TrimSuffix(gqlErr.Message, "."))
		}
		return nil, err
	}
	if len(doc.Operations) != 1 || doc.Operations[0].Operation != ast.Query {
		return nil, errors.New("custom pack saved queries must contain one read-only operation")
	}
	return doc, nil
}

func packQueryTables(bundle *packs.Bundle, bindings map[string]string) ([]map[string]string, error) {
	tables, _, err := bindPackQueries(bundle, bindings)
	return tables, err
}

// bindPackQueries is bindPackQueries(): the pack-owned table alias for each
// root field of each saved query, in document order, and the bound saved
// queries by artifact path. The printed text is gqlparser's, not graphql-js's.
func bindPackQueries(bundle *packs.Bundle, bindings map[string]string) ([]map[string]string, map[string]string, error) {
	tables := []map[string]string{}
	queries := map[string]string{}
	var sources, databases []packs.Artifact
	for _, a := range bundle.Artifacts {
		if a.Kind == packs.KindSource {
			sources = append(sources, a)
			if a.Record()["kind"] == "database" {
				databases = append(databases, a)
			}
		}
	}
	if len(databases) == 0 {
		return tables, queries, nil
	}
	names := map[string]string{}
	defaultDatabase := ""
	for i, a := range databases {
		name := packString(a.Record()["name"])
		if bound, ok := bindings[a.Key]; ok {
			names[name] = bound
		} else {
			names[name] = name
		}
		if i == 0 && len(sources) == 1 {
			defaultDatabase = name
		}
	}
	for _, art := range bundle.Artifacts {
		if art.Kind != packs.KindSavedQuery {
			continue
		}
		doc, err := readPackQuery(packString(art.Content))
		if err != nil {
			return nil, nil, err
		}
		roots := map[*ast.Field]bool{}
		var collect func(set ast.SelectionSet, seen []string) error
		collect = func(set ast.SelectionSet, seen []string) error {
			for _, sel := range set {
				switch s := sel.(type) {
				case *ast.Field:
					roots[s] = true
				case *ast.InlineFragment:
					if err := collect(s.SelectionSet, seen); err != nil {
						return err
					}
				case *ast.FragmentSpread:
					fragment := doc.Fragments.ForName(s.Name)
					if fragment == nil || slices.Contains(seen, s.Name) {
						return errors.New("invalid saved query fragment")
					}
					if err := collect(fragment.SelectionSet, append(slices.Clone(seen), s.Name)); err != nil {
						return err
					}
				}
			}
			return nil
		}
		if err := collect(doc.Operations[0].SelectionSet, nil); err != nil {
			return nil, nil, err
		}
		var visit func(set ast.SelectionSet) error
		visit = func(set ast.SelectionSet) error {
			for _, sel := range set {
				switch s := sel.(type) {
				case *ast.Field:
					var database []*ast.Directive
					for _, d := range s.Directives {
						if d.Name == "database" {
							database = append(database, d)
						}
					}
					if len(database) > 1 {
						return errors.New("duplicate database directive")
					}
					if len(database) > 0 || roots[s] {
						logical := ""
						var arg *ast.Value
						if len(database) > 0 {
							if a := database[0].Arguments.ForName("name"); a != nil {
								arg = a.Value
							}
						}
						switch {
						case arg != nil && (arg.Kind == ast.StringValue || arg.Kind == ast.BlockValue || arg.Kind == ast.EnumValue):
							logical = arg.Raw
						case len(database) == 0:
							logical = defaultDatabase
						}
						if logical == "" || names[logical] == "" {
							return fmt.Errorf(`saved query %s must select a declared database with @database(name: "source_name")`, art.Key)
						}
						if roots[s] {
							name := "pack_" + packs.SHA256([]byte(bundle.Manifest.Metadata.ID + ":" + logical + ":" + names[logical] + ":" + s.Name))[:20]
							if !slices.ContainsFunc(tables, func(t map[string]string) bool { return t["name"] == name }) {
								tables = append(tables, map[string]string{"name": name, "table": s.Name, "source": names[logical]})
							}
						}
						kept := slices.DeleteFunc(slices.Clone(s.Directives), func(d *ast.Directive) bool { return d.Name == "database" })
						s.Directives = append(kept, &ast.Directive{Name: "database", Arguments: ast.ArgumentList{
							{Name: "name", Value: &ast.Value{Kind: ast.StringValue, Raw: names[logical]}},
						}})
						if roots[s] {
							if s.Alias == "" {
								s.Alias = s.Name
							}
							s.Name = "pack_" + packs.SHA256([]byte(bundle.Manifest.Metadata.ID + ":" + logical + ":" + names[logical] + ":" + s.Name))[:20]
						}
					}
					if err := visit(s.SelectionSet); err != nil {
						return err
					}
				case *ast.InlineFragment:
					if err := visit(s.SelectionSet); err != nil {
						return err
					}
				}
			}
			return nil
		}
		type definition struct {
			start int
			set   ast.SelectionSet
		}
		var defs []definition
		for _, op := range doc.Operations {
			defs = append(defs, definition{op.Position.Start, op.SelectionSet})
		}
		for _, f := range doc.Fragments {
			defs = append(defs, definition{f.Position.Start, f.SelectionSet})
		}
		slices.SortFunc(defs, func(a, b definition) int { return a.start - b.start })
		for _, d := range defs {
			if err := visit(d.set); err != nil {
				return nil, nil, err
			}
		}
		var printed strings.Builder
		formatter.NewFormatter(&printed, formatter.WithIndent("  ")).FormatQueryDocument(doc)
		queries[art.Path] = printed.String()
	}
	return tables, queries, nil
}
