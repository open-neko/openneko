package webfront

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/open-neko/neko/apps/openneko/internal/gjstore"
	"gopkg.in/yaml.v3"
)

const packConfigAttempts = 8

var (
	conflictRevision        = regexp.MustCompile(`(?i)current catalog_revision[^a-f0-9]*([a-f0-9]{64})`)
	noKeystoreMessage       = regexp.MustCompile(`(?i)secrets\.keystore\.key must be set`)
	noRemoteFilesMessage    = regexp.MustCompile(`(?i)gj_config\.(update_saved_queries|remove_saved_queries)' not found`)
	oldGraphjinConfigFields = regexp.MustCompile(`(?i)'(valid|preview_id|errors_json|catalog_revision|applied)' is not a column or a function|Cannot query field "(valid|preview_id|errors_json|catalog_revision|applied)"`)
)

type appliedPackGraphjin struct {
	catalogRevision any
	restore         func(context.Context) error
}

type packGraphjinUpdate struct {
	update            *jsObj
	ownedSources      map[string]bool
	ownedTables       map[string]bool
	ownedSavedQueries map[string]bool
	discovered        []any
	replaceSections   bool
	// actor and reason go in the history of the stored configuration.
	actor, reason string
}

func unsupportedGraphjinConfigAPI(messages []string) error {
	for _, m := range messages {
		if noKeystoreMessage.MatchString(m) {
			return errors.New(graphjinNoKeystoreMessage)
		}
	}
	for _, m := range messages {
		if noRemoteFilesMessage.MatchString(m) {
			return fmt.Errorf("This DeepORG cannot take pack saved queries and OpenAPI documents through its API. Upgrade DeepORG to 3.21.0 or later, then install the pack again. (DeepORG said: %s)", m)
		}
	}
	for _, m := range messages {
		if oldGraphjinConfigFields.MatchString(m) {
			return fmt.Errorf("DeepORG on this OpenNeko install is too old to apply pack configuration. Pack configuration needs DeepORG 3.18.35 or later. Upgrade DeepORG, then install the pack again. (DeepORG said: %s)", m)
		}
	}
	return nil
}

func isCatalogRevisionConflict(messages []string) bool {
	for _, m := range messages {
		if strings.Contains(m, "expected_catalog_revision") && strings.Contains(m, "does not match") {
			return true
		}
	}
	return false
}

func revisionFromConflict(messages []string) any {
	for _, m := range messages {
		if match := conflictRevision.FindStringSubmatch(m); match != nil {
			return match[1]
		}
	}
	return nil
}

func configObjects(v any) []any {
	if text, ok := v.(string); ok {
		parsed, err := jsParse([]byte(text))
		if err != nil {
			return []any{}
		}
		return configObjects(parsed)
	}
	if _, ok := v.([]any); !ok {
		v = jsValueOf(v)
	}
	out := []any{}
	list, _ := v.([]any)
	for _, item := range list {
		if o, ok := item.(*jsObj); ok {
			out = append(out, o)
		}
	}
	return out
}

// durablePackTables drops `database` from a table bound to a source: DeepORG
// needs it on a live patch that adds the source and rejects it on a reload.
func durablePackTables(v any) []any {
	list := configObjects(v)
	out := make([]any, len(list))
	for i, item := range list {
		table := item.(*jsObj)
		if source, ok := table.vals["source"].(string); !ok || jsTrim(source) == "" {
			out[i] = table
			continue
		}
		durable := &jsObj{}
		for _, k := range table.ordered() {
			if k != "database" {
				durable.set(k, table.vals[k])
			}
		}
		out[i] = durable
	}
	return out
}

func mergeByKey(current, additions []any, key func(*jsObj) string) []any {
	merged := &jsObj{}
	for _, list := range [][]any{current, additions} {
		for _, item := range list {
			o := item.(*jsObj)
			merged.set(key(o), o)
		}
	}
	out := make([]any, 0, len(merged.keys))
	for _, k := range merged.keys {
		out = append(out, merged.vals[k])
	}
	return out
}

func nameKey(o *jsObj) string         { return jsStr(o.vals["name"]) }
func tableKey(o *jsObj) string        { return jsStr(o.vals["source"]) + ":" + jsStr(o.vals["name"]) }
func relationshipKey(o *jsObj) string { return jsStr(o.vals["from"]) + "->" + jsStr(o.vals["to"]) }

func objectNames(list []any) map[string]bool {
	names := map[string]bool{}
	for _, item := range list {
		names[jsStr(item.(*jsObj).vals["name"])] = true
	}
	return names
}

func foldedHas(set map[string]bool, name string) bool {
	for k, v := range set {
		if v && strings.EqualFold(k, name) {
			return true
		}
	}
	return false
}

func assertPackOwnsSources(requested []any, current map[string]bool, owned map[string]bool) error {
	for _, item := range requested {
		name := jsStr(item.(*jsObj).vals["name"])
		if name != "" && foldedHas(current, name) && !foldedHas(owned, name) {
			return fmt.Errorf("DeepORG source %s already exists and is not owned by this pack", name)
		}
	}
	return nil
}

// assertPackOwnsTables refuses a requested table name that an existing table
// holds in any letter case, unless the pack's earlier install made that
// table: its name is in owned, or it reads from a source the pack owns.
func assertPackOwnsTables(requested, existing []any, owned, ownedSources map[string]bool) error {
	if owned == nil {
		return nil
	}
	for _, item := range requested {
		name := jsStr(item.(*jsObj).vals["name"])
		for _, e := range existing {
			table := e.(*jsObj)
			if !strings.EqualFold(jsStr(table.vals["name"]), name) || foldedHas(owned, name) {
				continue
			}
			if source := jsStr(table.vals["source"]); source == "" || !foldedHas(ownedSources, source) {
				return fmt.Errorf("DeepORG table %s already exists and is not owned by this pack", name)
			}
		}
	}
	return nil
}

type tableConflictError struct {
	source string
	tables []string
}

func (c *tableConflictError) Error() string {
	return fmt.Sprintf("The data source %[1]s already reads tables that this pack needs. Remove the data source %[1]s in Data settings if nothing else uses it, or ask the publisher of the pack for a version that uses it.", c.source)
}

func (c *tableConflictError) detail() string {
	return fmt.Sprintf("The data source %s reads these tables of the pack: %s.", c.source, strings.Join(c.tables, ", "))
}

// assertPackShadowsNoTable refuses a requested table name that DeepORG
// already found in another source, unless the pack's earlier install made it.
func assertPackShadowsNoTable(requested, discovered []any, owned, ownedSources map[string]bool) error {
	var conflict *tableConflictError
	for _, item := range requested {
		entry := item.(*jsObj)
		name, own := jsStr(entry.vals["name"]), jsStr(entry.vals["source"])
		if own == "" {
			own = jsStr(entry.vals["database"])
		}
		if name == "" || foldedHas(owned, name) {
			continue
		}
		for _, d := range discovered {
			table := d.(*jsObj)
			source := jsStr(table.vals["source"])
			if !strings.EqualFold(jsStr(table.vals["name"]), name) || strings.EqualFold(source, own) || foldedHas(ownedSources, source) {
				continue
			}
			if conflict == nil {
				conflict = &tableConflictError{source: source}
			}
			if strings.EqualFold(source, conflict.source) && !slices.Contains(conflict.tables, name) {
				conflict.tables = append(conflict.tables, name)
			}
		}
	}
	if conflict == nil {
		return nil
	}
	return conflict
}

const packCatalogPage = 1000

// packDiscoveredTables lists every table that DeepORG knows, also the
// tables that it found in a database and that have no config entry.
func (a *API) packDiscoveredTables(ctx context.Context, endpoint, orgID string) ([]any, error) {
	token, err := a.graphjinAdminToken(orgID, 120*time.Second)
	if err != nil {
		return nil, err
	}
	var tables []any
	for offset := 0; offset < 200_000; offset += packCatalogPage {
		page, ok := catalogPage(ctx, endpoint, token, fmt.Sprintf(`query PackTables { gj_catalog(where: { kind: { eq: "table" } }, limit: %d, offset: %d, order_by: { id: asc }) { id database_name table_name } }`,
			packCatalogPage, offset))
		if !ok {
			return nil, errors.New("DeepORG did not list its tables, so the pack cannot check its table names; try again")
		}
		for _, row := range page {
			tables = append(tables, jsObjOf("name", deref(row.TableName), "source", deref(row.DatabaseName)))
		}
		if len(page) < packCatalogPage {
			break
		}
	}
	return tables, nil
}

// writePackGraphjin writes the DeepORG update of a pack with its table check.
// When DeepORG cannot list its tables before the write, as with a stale
// login, it writes first and checks the tables after the write. When DeepORG
// still cannot list them, the write goes back, so the old settings stay, and
// the error is refused.
func (a *API) writePackGraphjin(ctx context.Context, endpoint, orgID string, in packGraphjinUpdate, check bool,
	write func(packGraphjinUpdate) (*appliedPackGraphjin, error), refused string) (*appliedPackGraphjin, error) {
	later := false
	if check {
		discovered, err := a.packDiscoveredTables(ctx, endpoint, orgID)
		in.discovered, later = discovered, err != nil
	}
	applied, err := write(in)
	if err != nil {
		if later && errors.Is(err, gjstore.ErrReload) {
			return nil, a.packReloadRefusal(ctx, endpoint, orgID, err, refused)
		}
		return nil, err
	}
	if !later {
		return applied, nil
	}
	discovered, err := a.packDiscoveredTables(ctx, endpoint, orgID)
	if err != nil {
		err = errors.New(refused)
	} else {
		err = assertPackShadowsNoTable(configObjects(in.update.vals["tables"]), discovered, in.ownedTables, in.ownedSources)
	}
	if err == nil {
		return applied, nil
	}
	if applied.restore(context.WithoutCancel(ctx)) != nil {
		return applied, a.packReloadRefusal(ctx, endpoint, orgID, gjstore.ErrPutBack, refused)
	}
	return nil, err
}

const (
	packGraphjinDown    = "OpenNeko cannot reach DeepORG, so it could not save the new login. Try again in a few minutes."
	packLoginNotPutBack = "OpenNeko could not save the new login and could not put the old settings back. Open the pack settings and save the login again."
)

func (a *API) packReloadRefusal(ctx context.Context, endpoint, orgID string, err error, refused string) error {
	switch {
	case !a.graphjinAnswers(context.WithoutCancel(ctx), orgID, endpoint):
		return errors.New(packGraphjinDown)
	case errors.Is(err, gjstore.ErrPutBack):
		return errors.New(packLoginNotPutBack)
	}
	return errors.New(refused)
}

func (a *API) packGraphjinMutation(ctx context.Context, endpoint, orgID, query string, variables *jsObj) (any, []string, error) {
	token, err := a.mintGraphjinToken(graphjinClaims{orgID: orgID, userID: "pack-installer", role: "admin"}, 120*time.Second)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	return gjPostVars(ctx, endpoint, token, query, variables)
}

type gjConfigResult struct {
	row      *jsObj
	messages []string
	failed   bool
}

// runGjConfig sends one preview or apply. A transport error whose text names
// a stale revision comes back as a failed result, as Node's catch did.
func (a *API) runGjConfig(ctx context.Context, endpoint, orgID, mode string, previewID, revision any, update *jsObj, fields string) (gjConfigResult, error) {
	input := jsObjOf("mode", mode)
	if previewID != nil {
		input.set("preview_id", previewID)
	}
	input.set("expected_catalog_revision", revision)
	for _, k := range update.ordered() {
		input.set(k, update.vals[k])
	}
	literal, definitions, variables := graphjinInputWithJSONVariables(input)
	data, messages, err := a.packGraphjinMutation(ctx, endpoint, orgID,
		`mutation`+definitions+` { gj_config(id: "current", update: `+literal+`) { `+fields+` } }`, variables)
	if err != nil {
		if isCatalogRevisionConflict([]string{err.Error()}) {
			return gjConfigResult{messages: []string{err.Error()}, failed: true}, nil
		}
		return gjConfigResult{}, err
	}
	row, _ := firstOf(jsGet(data, "gj_config")).(*jsObj)
	if row == nil {
		row = &jsObj{}
	}
	all := append([]string{}, messages...)
	if text, ok := row.vals["errors_json"].(string); ok && text != "" {
		all = append(all, text)
	}
	if err := unsupportedGraphjinConfigAPI(all); err != nil {
		return gjConfigResult{}, err
	}
	return gjConfigResult{row: row, messages: all, failed: len(messages) > 0}, nil
}

func failureText(messages []string, fallback string) string {
	if len(messages) == 0 {
		return fallback
	}
	return strings.Join(messages, "; ")
}

type liveConfig struct {
	revision                       any
	sources, tables, relationships []any
}

func (a *API) readPackLiveConfig(ctx context.Context, endpoint, orgID string) (*liveConfig, error) {
	live, err := a.readLiveGraphjinConfig(ctx, endpoint, orgID)
	if err != nil {
		return nil, err
	}
	return &liveConfig{revision: live["catalogRevision"], sources: configObjects(live["sources"]),
		tables: configObjects(live["tables"]), relationships: configObjects(live["relationships"])}, nil
}

// previewThenApplyLive is previewThenApplyLive(): one gj_config update on a
// DeepORG that keeps its own config, retried on a stale revision.
func (a *API) previewThenApplyLive(ctx context.Context, endpoint, orgID string, build func(*liveConfig) (*jsObj, error)) (*liveConfig, *jsObj, any, error) {
	var conflict any
	for attempt := 1; attempt <= packConfigAttempts; attempt++ {
		live, err := a.readPackLiveConfig(ctx, endpoint, orgID)
		if err != nil {
			return nil, nil, nil, err
		}
		if live.revision == nil {
			return nil, nil, nil, errors.New("pack DeepORG config revision unavailable")
		}
		revision := live.revision
		if conflict != nil {
			revision = conflict
		}
		update, err := build(live)
		if err != nil {
			return nil, nil, nil, err
		}
		const fields = "valid applied preview_id catalog_revision errors_json"
		preview, err := a.runGjConfig(ctx, endpoint, orgID, "preview", nil, revision, update, fields)
		if err != nil {
			return nil, nil, nil, err
		}
		if preview.failed || preview.row == nil || preview.row.vals["valid"] != true || !jsTruthy(preview.row.vals["preview_id"]) {
			if attempt < packConfigAttempts && isCatalogRevisionConflict(preview.messages) {
				conflict = revisionFromConflict(preview.messages)
				continue
			}
			return nil, nil, nil, fmt.Errorf("pack DeepORG config preview failed: %s", failureText(preview.messages, "invalid preview"))
		}
		applied, err := a.runGjConfig(ctx, endpoint, orgID, "apply", preview.row.vals["preview_id"], revision, update, fields)
		if err != nil {
			return nil, nil, nil, err
		}
		if applied.failed || applied.row == nil || applied.row.vals["applied"] != true {
			if attempt < packConfigAttempts && isCatalogRevisionConflict(applied.messages) {
				conflict = revisionFromConflict(applied.messages)
				continue
			}
			return nil, nil, nil, fmt.Errorf("pack DeepORG config apply failed: %s", failureText(applied.messages, "apply rejected"))
		}
		return live, update, applied.row.vals["catalog_revision"], nil
	}
	return nil, nil, nil, errors.New("pack DeepORG config revision did not stabilize")
}

// applyPackGraphjinConfigLive is applyPackGraphjinConfigLive(): DeepORG
// writes its own config, and the restore is a compensating update.
func (a *API) applyPackGraphjinConfigLive(ctx context.Context, endpoint, orgID string, in packGraphjinUpdate) (*appliedPackGraphjin, error) {
	requestedSources := configObjects(in.update.vals["update_sources"])
	requestedTables := configObjects(in.update.vals["tables"])
	requestedRelationships := configObjects(in.update.vals["relationships"])
	_, hasRelationships := in.update.vals["relationships"]
	before, update, revision, err := a.previewThenApplyLive(ctx, endpoint, orgID, func(live *liveConfig) (*jsObj, error) {
		if err := assertPackOwnsSources(requestedSources, objectNames(live.sources), in.ownedSources); err != nil {
			return nil, err
		}
		if err := assertPackOwnsTables(requestedTables, live.tables, in.ownedTables, in.ownedSources); err != nil {
			return nil, err
		}
		if err := assertPackShadowsNoTable(requestedTables, in.discovered, in.ownedTables, in.ownedSources); err != nil {
			return nil, err
		}
		out := &jsObj{}
		for _, k := range in.update.ordered() {
			if k != "relationships" {
				out.set(k, in.update.vals[k])
			}
		}
		if len(requestedTables) > 0 {
			out.set("tables", durablePackTables(requestedTables))
		}
		if in.replaceSections && hasRelationships {
			out.set("relationships", requestedRelationships)
		} else if len(requestedRelationships) > 0 {
			out.set("relationships", mergeByKey(live.relationships, requestedRelationships, relationshipKey))
		}
		return out, nil
	})
	if err != nil {
		return nil, err
	}
	beforeSources, beforeTables := objectNames(before.sources), objectNames(before.tables)
	var addedSources, addedTables, addedSavedQueries []any
	for _, item := range requestedSources {
		if name := jsStr(item.(*jsObj).vals["name"]); name != "" && !beforeSources[name] {
			addedSources = append(addedSources, name)
		}
	}
	for _, item := range requestedTables {
		if name := jsStr(item.(*jsObj).vals["name"]); name != "" && !beforeTables[name] {
			addedTables = append(addedTables, name)
		}
	}
	for _, item := range configObjects(in.update.vals["update_saved_queries"]) {
		if name := jsStr(item.(*jsObj).vals["name"]); name != "" && !in.ownedSavedQueries[name] {
			addedSavedQueries = append(addedSavedQueries, name)
		}
	}
	_, relationshipsChanged := update.vals["relationships"]
	return &appliedPackGraphjin{catalogRevision: revision, restore: func(ctx context.Context) error {
		compensation := &jsObj{}
		if len(addedSources) > 0 {
			compensation.set("remove_sources", addedSources)
		}
		if len(addedTables) > 0 {
			compensation.set("remove_tables", addedTables)
		}
		if len(addedSavedQueries) > 0 {
			compensation.set("remove_saved_queries", addedSavedQueries)
		}
		if relationshipsChanged {
			compensation.set("relationships", before.relationships)
		}
		if len(compensation.keys) == 0 {
			return nil
		}
		_, _, _, err := a.previewThenApplyLive(ctx, endpoint, orgID, func(*liveConfig) (*jsObj, error) { return compensation, nil })
		return err
	}}, nil
}

func writeFileAtomic(path string, content []byte, mode os.FileMode, suffix string) error {
	temporary := path + "." + uuid.NewString() + suffix
	if err := os.WriteFile(temporary, content, mode); err != nil {
		return err
	}
	if err := os.Chmod(temporary, mode); err != nil {
		_ = os.Remove(temporary)
		return err
	}
	if err := os.Rename(temporary, path); err != nil {
		_ = os.Remove(temporary)
		return err
	}
	return nil
}

// applyPackGraphjinConfig writes a pack's update to the stored configuration
// and waits for DeepORG to load it. The restore puts the old document back
// when no later change is in the store.
func (a *API) applyPackGraphjinConfig(ctx context.Context, in packGraphjinUpdate) (*appliedPackGraphjin, error) {
	actor, reason := in.actor, in.reason
	if actor == "" {
		actor = "pack"
	}
	if reason == "" {
		reason = "pack configuration"
	}
	applied, err := a.changeGraphjin(ctx, gjstore.Change{Actor: actor, Reason: reason, Reload: true, Edit: func(doc []byte) ([]byte, error) {
		return packDocument(doc, in)
	}})
	if err != nil {
		return nil, err
	}
	return &appliedPackGraphjin{catalogRevision: applied.Version, restore: func(ctx context.Context) error {
		return a.restoreGraphjin(ctx, actor, "put back: "+reason, applied)
	}}, nil
}

// packDocument is doc with a pack's update: its sources, and its roles,
// tables and relationships merged by name.
func packDocument(doc []byte, in packGraphjinUpdate) ([]byte, error) {
	var plain any
	if err := yaml.Unmarshal(doc, &plain); err != nil {
		return nil, fmt.Errorf("DeepORG config is not valid YAML: %w", err)
	}
	durable, _ := jsValueOf(plain).(*jsObj)
	if durable == nil {
		durable = &jsObj{}
	}
	requestedTables := configObjects(in.update.vals["tables"])
	requestedRelationships := configObjects(in.update.vals["relationships"])
	requestedRoles := configObjects(in.update.vals["roles"])
	_, hasTables := in.update.vals["tables"]
	_, hasRelationships := in.update.vals["relationships"]
	if err := assertPackOwnsSources(configObjects(in.update.vals["update_sources"]), objectNames(configObjects(durable.vals["sources"])), in.ownedSources); err != nil {
		return nil, err
	}
	if err := assertPackOwnsTables(requestedTables, configObjects(durable.vals["tables"]), in.ownedTables, in.ownedSources); err != nil {
		return nil, err
	}
	if err := assertPackShadowsNoTable(requestedTables, in.discovered, in.ownedTables, in.ownedSources); err != nil {
		return nil, err
	}
	update := &jsObj{}
	for _, k := range in.update.ordered() {
		if k != "relationships" {
			update.set(k, in.update.vals[k])
		}
	}
	if len(requestedRoles) > 0 {
		update.set("roles", mergeByKey(configObjects(durable.vals["roles"]), requestedRoles, nameKey))
	}
	if in.replaceSections && hasTables {
		update.set("tables", requestedTables)
	} else if len(requestedTables) > 0 {
		update.set("tables", mergeByKey(configObjects(durable.vals["tables"]), requestedTables, tableKey))
	}
	if in.replaceSections && hasRelationships {
		update.set("relationships", requestedRelationships)
	} else if len(requestedRelationships) > 0 {
		update.set("relationships", mergeByKey(configObjects(durable.vals["relationships"]), requestedRelationships, relationshipKey))
	}
	merged, err := mergeGraphjinConfigUpdate(doc, update)
	if err != nil {
		return nil, err
	}
	root := merged.Content[0]
	if tables, ok := update.vals["tables"]; ok {
		yamlMapSet(root, "tables", jsToYAMLNode(durablePackTables(tables)))
	}
	if roles, ok := update.vals["roles"]; ok {
		yamlMapSet(root, "roles", jsToYAMLNode(roles))
	}
	if relationships, ok := update.vals["relationships"]; ok {
		yamlMapSet(root, "relationships", jsToYAMLNode(relationships))
	}
	text, err := encodeYAML(merged)
	return []byte(text), err
}
