package webfront

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/open-neko/neko/apps/openneko/internal/gjstore"
)

// apiOperationView is one operation of an API source for the admin screen.
type apiOperationView struct {
	Spec      string `json:"spec"`
	Operation string `json:"operation"`
	Method    string `json:"method"`
	Path      string `json:"path"`
	Summary   string `json:"summary,omitempty"`
	Write     bool   `json:"write"`
	// Access is blocked, admins or everyone. A read operation is everyone.
	Access string `json:"access"`
}

var apiOperationMethods = []string{"get", "post", "put", "patch", "delete"}

// apiOperations lists the operations of one OpenAPI document with the
// settings that the source config holds for them.
func apiOperations(spec, document string, settings *jsObj) []apiOperationView {
	var doc struct {
		Paths map[string]map[string]yaml.Node `yaml:"paths"`
	}
	if yaml.Unmarshal([]byte(document), &doc) != nil {
		return nil
	}
	out := []apiOperationView{}
	for path, item := range doc.Paths {
		for _, method := range apiOperationMethods {
			node, ok := item[method]
			if !ok {
				continue
			}
			var op struct {
				ID      string `yaml:"operationId"`
				Summary string `yaml:"summary"`
			}
			if node.Decode(&op) != nil || op.ID == "" {
				continue
			}
			view := apiOperationView{Spec: spec, Operation: op.ID, Method: strings.ToUpper(method), Path: path,
				Summary: cutRunes(op.Summary, 160), Write: method != "get", Access: "everyone"}
			if view.Write {
				view.Access = "blocked"
				if set, _ := settings.get(op.ID).(*jsObj); set != nil && set.vals["expose_mutation"] == true {
					view.Access = "admins"
					roles := configList(set.vals["allowed_roles"])
					if slices.ContainsFunc(roles, func(r any) bool { return textOf(r) != "admin" }) {
						view.Access = "everyone"
					}
				}
			}
			out = append(out, view)
		}
	}
	slices.SortFunc(out, func(x, y apiOperationView) int {
		if c := strings.Compare(x.Path, y.Path); c != 0 {
			return c
		}
		return slices.Index(apiOperationMethods, strings.ToLower(x.Method)) - slices.Index(apiOperationMethods, strings.ToLower(y.Method))
	})
	return out
}

func (o *jsObj) get(key string) any {
	if o == nil {
		return nil
	}
	return o.vals[key]
}

var errNoAPISource = errors.New("no API source has this name")

// sourceOperations lists the operations of the API source name.
func (a *API) sourceOperations(ctx context.Context, orgID, name string) ([]apiOperationView, error) {
	store, err := a.graphjinStore(ctx)
	if err != nil {
		return nil, err
	}
	doc, _, err := store.Read(ctx)
	if err != nil {
		return nil, err
	}
	var source *jsObj
	for _, item := range configObjects(documentSection(doc, "sources")) {
		if o := item.(*jsObj); strings.EqualFold(textOf(o.vals["name"]), name) && textOf(o.vals["kind"]) == "api" {
			source = o
		}
	}
	if source == nil {
		return nil, errNoAPISource
	}
	specs, _ := source.vals["specs"].(*jsObj)
	keys := []string{}
	if specs != nil {
		keys = specs.ordered()
	}
	if file, err := managedOpenAPISpecFilename(orgID, name); err == nil {
		if key := strings.TrimSuffix(file, ".yaml"); !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	operations := []apiOperationView{}
	for _, key := range keys {
		spec, _ := specs.get(key).(*jsObj)
		document := textOf(spec.get("document"))
		if document == "" {
			text, err := os.ReadFile(filepath.Join(store.Dir, "specs", key+".yaml"))
			if err != nil {
				continue
			}
			document = string(text)
		}
		settings, _ := spec.get("operations").(*jsObj)
		operations = append(operations, apiOperations(key, document, settings)...)
	}
	return operations, nil
}

// graphjinSourceOperations lists the operations of an API source.
func (a *API) graphjinSourceOperations(w http.ResponseWriter, r *http.Request) {
	act, ok := a.settingsAdmin(w, r)
	if !ok {
		return
	}
	name := strings.TrimSpace(r.URL.Query().Get("source"))
	operations, err := a.sourceOperations(r.Context(), act.OrgID, name)
	if errors.Is(err, errNoAPISource) {
		sendError(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	sendJSON(w, http.StatusOK, map[string]any{"source": name, "operations": operations})
}

var everyRole = []any{"admin", "member", "service", "user"}

// setAPIOperations sets who may call each named write operation of an API
// source, in one change. The source allows writes; each operation names
// its own roles, and an operation that is not named stays blocked.
func (a *API) setAPIOperations(ctx context.Context, act actor, name string, wanted []any) (*jsObj, error) {
	owned, err := a.packSources(ctx, act.OrgID)
	if err != nil {
		return nil, err
	}
	if pack := owned[strings.ToLower(name)]; pack != "" {
		return nil, fmt.Errorf("the pack %s owns the source %s and sets its operations", pack, name)
	}
	known, err := a.sourceOperations(ctx, act.OrgID, name)
	if err != nil {
		return nil, err
	}
	specs, capabilities, opens := &jsObj{}, &jsObj{}, false
	for _, item := range wanted {
		o, _ := item.(*jsObj)
		spec, operation, access := textOf(o.get("spec")), textOf(o.get("operation")), textOf(o.get("access"))
		at := slices.IndexFunc(known, func(k apiOperationView) bool { return k.Spec == spec && k.Operation == operation })
		if at < 0 || !known[at].Write {
			return nil, fmt.Errorf("%s has no write operation named %s", name, operation)
		}
		patch := jsObjOf("expose_mutation", false, "allowed_roles", []any{})
		switch access {
		case "blocked":
		case "admins", "everyone":
			roles := []any{"admin"}
			if access == "everyone" {
				roles = everyRole
			}
			patch = jsObjOf("expose_mutation", true, "allowed_roles", roles)
			opens = true
			capabilities.set("api.write", true)
			if known[at].Method == "DELETE" {
				capabilities.set("api.delete", true)
			}
		default:
			return nil, errors.New("access must be blocked, admins or everyone")
		}
		entry, _ := specs.vals[spec].(*jsObj)
		if entry == nil {
			entry = jsObjOf("operations", &jsObj{})
			specs.set(spec, entry)
		}
		entry.vals["operations"].(*jsObj).set(operation, patch)
	}
	if len(specs.keys) == 0 {
		return nil, errors.New("name the operations to set")
	}
	source := jsObjOf("name", name, "specs", specs)
	update := jsObjOf("update_sources", []any{source})
	if opens {
		// DeepORG checks read_only before capabilities, access and roles.
		source.set("read_only", false)
		source.set("capabilities", capabilities)
		update.set("source_patches", []any{jsObjOf("name", name, "access", jsObjOf("write", "authenticated"))})
	}
	applied, err := a.changeGraphjin(ctx, gjstore.Change{Actor: act.UserID, Reason: "set API operations: " + name, Edit: func(doc []byte) ([]byte, error) {
		merged, err := mergeGraphjinConfigUpdate(doc, update)
		if err != nil {
			return nil, err
		}
		text, err := encodeYAML(merged)
		return []byte(text), err
	}})
	if err != nil {
		return nil, err
	}
	return jsObjOf("action", "set_api_operations", "version", applied.Version, "changed", applied.Changed), nil
}
