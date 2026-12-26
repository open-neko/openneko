package webfront

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/open-neko/neko/apps/openneko/internal/gjstore"
)

// The routes in this file are the admin screens that change the customer
// DeepORG configuration: sources, table access and the version history.

type sourceView struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Type     string `json:"type,omitempty"`
	Host     string `json:"host,omitempty"`
	Port     any    `json:"port,omitempty"`
	Database string `json:"dbname,omitempty"`
	User     string `json:"user,omitempty"`
	ReadOnly bool   `json:"readOnly"`
	Default  bool   `json:"isDefault"`
	Read     string `json:"read,omitempty"`
	Write    string `json:"write,omitempty"`
	Pack     string `json:"pack,omitempty"`
}

func textOf(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	}
	return jsTemplate(v)
}

func sourceViews(doc []byte) []sourceView {
	out := []sourceView{}
	for _, item := range configObjects(documentSection(doc, "sources")) {
		o := redactSourceConfig(item).(*jsObj)
		v := sourceView{Name: textOf(o.vals["name"]), Kind: textOf(o.vals["kind"]), Type: textOf(o.vals["type"]),
			Host: textOf(o.vals["host"]), Port: o.vals["port"], Database: textOf(o.vals["dbname"]), User: textOf(o.vals["user"]),
			ReadOnly: o.vals["read_only"] == true, Default: o.vals["default"] == true}
		if v.Kind == "" {
			v.Kind = "database"
		}
		if access, ok := o.vals["access"].(*jsObj); ok {
			v.Read, v.Write = textOf(access.vals["read"]), textOf(access.vals["write"])
		}
		out = append(out, v)
	}
	return out
}

// packSources maps a source name to the pack that owns it.
func (a *API) packSources(ctx context.Context, orgID string) (map[string]string, error) {
	rows, err := a.DB.Query(ctx, `select a.target_ref, i.pack_id from pack_artifact a join pack_install i on i.id = a.pack_install_id
		where i.org_id = $1 and a.artifact_kind = 'source' and i.status <> 'uninstalled'`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var name, pack string
		if err := rows.Scan(&name, &pack); err != nil {
			return nil, err
		}
		out[strings.ToLower(name)] = pack
	}
	return out, rows.Err()
}

func (a *API) graphjinSources(w http.ResponseWriter, r *http.Request) {
	act, ok := a.settingsAdmin(w, r)
	if !ok {
		return
	}
	doc, err := a.graphjinDocument(r.Context())
	if err != nil {
		sendError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	owned, err := a.packSources(r.Context(), act.OrgID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	sources := sourceViews(doc)
	for i := range sources {
		sources[i].Pack = owned[strings.ToLower(sources[i].Name)]
	}
	sendJSON(w, http.StatusOK, map[string]any{"sources": sources})
}

func issueText(issues []any) string {
	if len(issues) == 0 {
		return ""
	}
	first, _ := issues[0].(*jsObj)
	if first == nil {
		return "the request is not valid"
	}
	message := textOf(first.vals["message"])
	var at []string
	if path, ok := first.vals["path"].([]any); ok {
		for _, p := range path {
			at = append(at, textOf(p))
		}
	}
	if len(at) == 0 {
		return message
	}
	return strings.Join(at, ".") + ": " + message
}

// graphjinSourceChange makes one change and answers when DeepORG serves
// it. On a failed reload the old configuration is back and the answer
// says so.
func (a *API) graphjinSourceChange(w http.ResponseWriter, r *http.Request) {
	act, ok := a.settingsAdmin(w, r)
	if !ok {
		return
	}
	body, ok := readSettingsJSON(w, r)
	if !ok {
		return
	}
	raw, _ := body.(*jsObj)
	if raw == nil {
		sendError(w, http.StatusBadRequest, "the change must be a JSON object")
		return
	}
	ctx := context.WithoutCancel(r.Context())
	var result *jsObj
	var err error
	if textOf(raw.vals["action"]) == "remove_source" {
		result, err = a.removeGraphjinSource(ctx, act, strings.TrimSpace(textOf(raw.vals["name"])))
	} else if textOf(raw.vals["action"]) == "set_api_operations" {
		result, err = a.setAPIOperations(ctx, act, strings.TrimSpace(textOf(raw.vals["name"])), configList(raw.vals["operations"]))
	} else {
		replace := raw.vals["replace"] == true
		if textOf(raw.vals["intent"]) == "" {
			raw.set("intent", "change from Admin settings")
		}
		issues := []any{}
		parsed, _ := sourceConfigChangeShape.parse(raw, []any{}, &issues).(*jsObj)
		if len(issues) > 0 || parsed == nil {
			sendError(w, http.StatusBadRequest, issueText(issues))
			return
		}
		if replace {
			parsed.set("replace", true)
		}
		result, err = a.applySourceConfigChange(ctx, act.OrgID, act.UserID, parsed)
	}
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, gjstore.ErrReload) {
			status = http.StatusConflict
		}
		a.reportSourceForm(ctx, act, r.URL.Query().Get("chat"), "the source "+textOf(raw.vals["name"])+" is not saved. "+err.Error()+" The form is still in the chat.")
		sendJSON(w, status, map[string]any{"error": err.Error(), "restored": errors.Is(err, gjstore.ErrReload)})
		return
	}
	a.reportSourceForm(ctx, act, r.URL.Query().Get("chat"), "the "+textOf(raw.vals["type"])+" source "+textOf(raw.vals["name"])+" is connected.")
	a.scheduleGroupGrantsApply(ctx, act.OrgID)
	sendJSON(w, http.StatusOK, map[string]any{"ok": true, "result": result})
}

func (a *API) removeGraphjinSource(ctx context.Context, act actor, name string) (*jsObj, error) {
	if name == "" {
		return nil, errors.New("name the source to remove")
	}
	owned, err := a.packSources(ctx, act.OrgID)
	if err != nil {
		return nil, err
	}
	if pack := owned[strings.ToLower(name)]; pack != "" {
		return nil, fmt.Errorf("the pack %s owns the source %s; remove the pack to remove its source", pack, name)
	}
	uploaded := false
	applied, err := a.changeGraphjin(ctx, gjstore.Change{Actor: act.UserID, Reason: "remove source: " + name, Edit: func(doc []byte) ([]byte, error) {
		at := slices.IndexFunc(sourceViews(doc), func(s sourceView) bool { return strings.EqualFold(s.Name, name) })
		if at < 0 {
			return nil, fmt.Errorf("no source is named %s", name)
		}
		uploaded = sourceViews(doc)[at].Kind == "file"
		merged, err := mergeGraphjinConfigUpdate(doc, jsObjOf("remove_sources", []any{name}))
		if err != nil {
			return nil, err
		}
		text, err := encodeYAML(merged)
		return []byte(text), err
	}})
	if err != nil {
		return nil, err
	}
	if uploaded {
		store, err := a.graphjinStore(ctx)
		if err != nil {
			return nil, err
		}
		// A bucket source has no uploaded files; clear then finds nothing.
		if err := newManagedSource(filepath.Join(store.Dir, "agentic.yml"), act.OrgID, name).clear(); err != nil {
			return nil, fmt.Errorf("the source is removed, but its uploaded files are not: %w", err)
		}
	}
	return jsObjOf("action", "remove_source", "version", applied.Version, "changed", applied.Changed), nil
}

type tableAccessView struct {
	Schema string `json:"schema,omitempty"`
	Table  string `json:"table"`
	// Access is everyone, admins or nobody.
	Access string `json:"access"`
}

func listedTable(list []string, schema, table string) bool {
	return slices.ContainsFunc(list, func(name string) bool {
		return strings.EqualFold(name, table) || schema != "" && strings.EqualFold(name, schema+"."+table)
	})
}

func (a *API) graphjinSourceTables(w http.ResponseWriter, r *http.Request) {
	act, ok := a.settingsAdmin(w, r)
	if !ok {
		return
	}
	name := strings.TrimSpace(r.URL.Query().Get("source"))
	doc, err := a.graphjinDocument(r.Context())
	if err != nil {
		sendError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	var blocked, admins []string
	found := false
	// DeepORG hangs the operations of an API source and the table of a
	// file source on the default database. They are not tables of it.
	var notTables []string
	for _, item := range configObjects(documentSection(doc, "sources")) {
		o := item.(*jsObj)
		if textOf(o.vals["kind"]) == "file" {
			notTables = append(notTables, strings.ToLower(textOf(o.vals["name"])))
		}
		if !strings.EqualFold(textOf(o.vals["name"]), name) {
			continue
		}
		found = true
		if access, ok := o.vals["access"].(*jsObj); ok {
			for _, v := range configList(access.vals["blocked_tables"]) {
				blocked = append(blocked, textOf(v))
			}
			for _, v := range configList(access.vals["admin_tables"]) {
				admins = append(admins, textOf(v))
			}
		}
	}
	if !found {
		sendError(w, http.StatusNotFound, "no source has this name")
		return
	}
	endpoint, err := a.defaultGraphjinEndpoint(r.Context(), act.OrgID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if endpoint == "" {
		sendError(w, http.StatusServiceUnavailable, "no DeepORG data source is on")
		return
	}
	catalog, err := a.fetchGraphjinColumnCatalog(r.Context(), act.OrgID, endpoint, []string{name})
	if err != nil {
		sendError(w, http.StatusBadGateway, "DeepORG did not list the tables: "+cutUTF16(err.Error(), 300))
		return
	}
	if token, err := a.graphjinToken(act.OrgID, "admin", 60*time.Second); err == nil {
		data, _, err := gjPost(r.Context(), endpoint, token, `query { gj_catalog(where: { kind: { eq: "api_operation" } }, limit: 2000) { name } }`)
		if err == nil {
			for _, row := range configList(jsGet(data, "gj_catalog")) {
				if o, _ := row.(*jsObj); o != nil {
					notTables = append(notTables, strings.ToLower(textOf(o.vals["name"])))
				}
			}
		}
	}
	tables := []tableAccessView{}
	seen := map[string]bool{}
	add := func(schema, table string) {
		key := strings.ToLower(schema + "." + table)
		if seen[key] {
			return
		}
		seen[key] = true
		access := "everyone"
		switch {
		case listedTable(blocked, schema, table):
			access = "nobody"
		case listedTable(admins, schema, table):
			access = "admins"
		}
		tables = append(tables, tableAccessView{Schema: schema, Table: table, Access: access})
	}
	for _, t := range realTables(catalog[name], notTables) {
		add(t.Schema, t.Table)
	}
	// DeepORG lists no blocked table, so the screen adds them from the config.
	for _, listed := range append(slices.Clone(blocked), admins...) {
		schema, table, cut := strings.Cut(listed, ".")
		if !cut {
			schema, table = "", listed
		}
		if !slices.ContainsFunc(tables, func(t tableAccessView) bool {
			return strings.EqualFold(t.Table, table) && (schema == "" || strings.EqualFold(t.Schema, schema))
		}) {
			add(schema, table)
		}
	}
	slices.SortFunc(tables, func(x, y tableAccessView) int {
		return strings.Compare(strings.ToLower(x.Schema+"."+x.Table), strings.ToLower(y.Schema+"."+y.Table))
	})
	sendJSON(w, http.StatusOK, map[string]any{"source": name, "tables": tables})
}

// realTables is the catalog's tables of a database without the names in
// notTables, which are in lower case.
func realTables(tables []catalogTableColumns, notTables []string) []catalogTableColumns {
	return slices.DeleteFunc(slices.Clone(tables), func(t catalogTableColumns) bool {
		return slices.Contains(notTables, strings.ToLower(t.Table))
	})
}

func configList(v any) []any {
	list, _ := v.([]any)
	return list
}

type configVersionView struct {
	ID        string `json:"id"`
	Actor     string `json:"actor"`
	ActorName string `json:"actorName"`
	Reason    string `json:"reason"`
	CreatedAt string `json:"createdAt"`
}

func (a *API) actorNames(ctx context.Context, orgID string, ids []string) map[string]string {
	out := map[string]string{}
	rows, err := a.DB.Query(ctx, `select id::text, coalesce(nullif(trim(name), ''), email) from app_user where org_id = $1 and id::text = any($2)`, orgID, ids)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		if rows.Scan(&id, &name) == nil {
			out[id] = name
		}
	}
	return out
}

func programActor(actor string) string {
	switch actor {
	case "migration":
		return "OpenNeko, at the upgrade"
	case "start":
		return "OpenNeko, at the start"
	case "pack":
		return "A pack"
	case "operator":
		return "The operator, on the server"
	case "openneko", "":
		return "OpenNeko"
	}
	return actor
}

func (a *API) graphjinHistory(w http.ResponseWriter, r *http.Request) {
	act, ok := a.settingsAdmin(w, r)
	if !ok {
		return
	}
	store, err := a.graphjinStore(r.Context())
	if err != nil {
		sendError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	versions, err := store.History(r.Context(), 200)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	ids := []string{}
	for _, v := range versions {
		ids = append(ids, v.Actor)
	}
	names := a.actorNames(r.Context(), act.OrgID, ids)
	out := make([]configVersionView, len(versions))
	for i, v := range versions {
		name := names[v.Actor]
		if name == "" {
			name = programActor(v.Actor)
		}
		out[i] = configVersionView{ID: strconv.FormatInt(v.ID, 10), Actor: v.Actor, ActorName: name, Reason: v.Reason,
			CreatedAt: v.CreatedAt.UTC().Format(time.RFC3339)}
	}
	sendJSON(w, http.StatusOK, map[string]any{"versions": out})
}

func redactedYAML(doc []byte) (string, error) {
	if len(doc) == 0 {
		return "", nil
	}
	v, err := yamlToJS(doc)
	if err != nil {
		return "", err
	}
	if v == nil {
		return "", nil
	}
	return encodeYAML(jsToYAMLNode(redactSourceConfig(v)))
}

func versionID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		sendError(w, http.StatusBadRequest, "the version is not valid")
		return 0, false
	}
	return id, true
}

// graphjinHistoryVersion gives one version and the one before it, with
// each secret hidden, so that the screen can show what changed.
func (a *API) graphjinHistoryVersion(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.settingsAdmin(w, r); !ok {
		return
	}
	id, ok := versionID(w, r)
	if !ok {
		return
	}
	store, err := a.graphjinStore(r.Context())
	if err != nil {
		sendError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	doc, previous, err := store.Document(r.Context(), id)
	if errors.Is(err, gjstore.ErrNoVersion) {
		sendError(w, http.StatusNotFound, "no version has this number")
		return
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	after, err := redactedYAML(doc)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	before, err := redactedYAML(previous)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	// A change of a secret alone shows no line, so the screen says it.
	sendJSON(w, http.StatusOK, map[string]any{"before": before, "after": after,
		"secretsChanged": before == after && string(doc) != string(previous)})
}

func (a *API) graphjinHistoryRestore(w http.ResponseWriter, r *http.Request) {
	act, ok := a.settingsAdmin(w, r)
	if !ok {
		return
	}
	id, ok := versionID(w, r)
	if !ok {
		return
	}
	store, err := a.graphjinStore(r.Context())
	if err != nil {
		sendError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	applied, err := store.Restore(context.WithoutCancel(r.Context()), act.UserID, id)
	if errors.Is(err, gjstore.ErrNoVersion) {
		sendError(w, http.StatusNotFound, "no version has this number")
		return
	}
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, gjstore.ErrReload) {
			status = http.StatusConflict
		}
		sendJSON(w, status, map[string]any{"error": err.Error(), "restored": errors.Is(err, gjstore.ErrReload)})
		return
	}
	sendJSON(w, http.StatusOK, map[string]any{"ok": true, "version": applied.Version, "changed": applied.Changed})
}
