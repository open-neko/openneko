package webfront

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"math"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/open-neko/neko/apps/openneko/assets"
	"github.com/open-neko/neko/apps/openneko/internal/packs"
	"github.com/open-neko/neko/apps/openneko/internal/secrets"
)

const changesetMaxResponseBytes = 2 * 1024 * 1024

const (
	adapterChangeset     = "changeset"
	adapterChangesetUndo = "changeset_undo"
	adapterHandoff       = "handoff"
)

type changesetMatch struct {
	Read     string `json:"read"`
	Expected string `json:"expected"`
	Value    any    `json:"value"`
}

type changesetItems struct {
	Read     string   `json:"read"`
	Expected string   `json:"expected"`
	Field    string   `json:"field"`
	Keys     []string `json:"keys"`
}

type changesetRule struct {
	Contains  bool            `json:"contains"`
	Equals    *changesetMatch `json:"equals"`
	NotEquals *changesetMatch `json:"notEquals"`
	AnyOf     []changesetRule `json:"anyOf"`
	AnyItem   *changesetItems `json:"anyItem"`
	EachItem  *changesetItems `json:"eachItem"`
}

type changesetConfirm struct {
	Ignore []string                  `json:"ignore"`
	Map    map[string]map[string]any `json:"map"`
	Rules  []changesetRule           `json:"rules"`
}

type changesetSecondRead struct {
	Path  string  `json:"path"`
	Param string  `json:"param"`
	From  string  `json:"from"`
	Field string  `json:"field"`
	Add   float64 `json:"add"`
}

type changesetDerive struct {
	Set       string               `json:"set"`
	FromPath  string               `json:"fromPath"`
	Read      *changesetSecondRead `json:"read"`
	Otherwise any                  `json:"otherwise"`
}

type changesetLookup struct {
	Label      string   `json:"label"`
	Keys       []string `json:"keys"`
	Collection string   `json:"collection"`
	Query      []struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	} `json:"query"`
}

type changesetIdentity struct {
	PathParam string `json:"pathParam"`
	BodyField string `json:"bodyField"`
	Label     string `json:"label"`
}

type changesetAsync struct {
	IDFields       []string  `json:"idFields"`
	StatusPath     string    `json:"statusPath"`
	ListFields     []string  `json:"listFields"`
	StatusFields   []string  `json:"statusFields"`
	Terminal       []float64 `json:"terminal"`
	Success        []float64 `json:"success"`
	TimeoutSeconds float64   `json:"timeoutSeconds"`
}

type changesetOperation struct {
	OperationID       string                   `json:"operationId"`
	MutationRoot      string                   `json:"mutationRoot"`
	ReadPath          string                   `json:"readPath"`
	BodyKey           string                   `json:"bodyKey"`
	InverseOperation  string                   `json:"inverseOperation"`
	EntityIDField     string                   `json:"entityIdField"`
	DefaultClass      int                      `json:"defaultClass"`
	EntityType        string                   `json:"entityType"`
	RecordLabel       string                   `json:"recordLabel"`
	Reversible        bool                     `json:"reversible"`
	NumericPathParams []string                 `json:"numericPathParams"`
	ResultMode        string                   `json:"resultMode"`
	Effect            string                   `json:"effect"`
	Identity          *changesetIdentity       `json:"identity"`
	OmitPath          bool                     `json:"omitPath"`
	Lookup            *changesetLookup         `json:"lookup"`
	Confirm           *changesetConfirm        `json:"confirm"`
	Expect            []changesetDerive        `json:"expect"`
	Reread            string                   `json:"reread"`
	Async             *changesetAsync          `json:"async"`
	Units             map[string]changesetUnit `json:"units"`
	BodyFields        []string                 `json:"bodyFields"`
	NoMoney           []string                 `json:"noMoney"`
}

type changesetReceipt struct {
	Name  string `json:"name"`
	Query string `json:"query"`
	Field string `json:"field"`
}

type changesetDefinition struct {
	Kind    string `json:"kind"`
	Domain  string `json:"domain"`
	Adapter struct {
		Kind            string                        `json:"kind"`
		Source          string                        `json:"source"`
		Operations      map[string]changesetOperation `json:"operations"`
		ReadPrefix      string                        `json:"readPrefix"`
		PathDefaults    map[string]any                `json:"pathDefaults"`
		Roles           map[string]string             `json:"roles"`
		Receipt         *changesetReceipt             `json:"receipt"`
		MinimizePreview bool                          `json:"minimizePreview"`
		HandoffKinds    []string                      `json:"handoffKinds"`
		RecordLabels    map[string]string             `json:"recordLabels"`
		SystemLabel     string                        `json:"systemLabel"`
	} `json:"adapter"`
}

// role is the general adapter kind.
func (d *changesetDefinition) role() string {
	return adapterRole(d.Adapter.Kind, len(d.Adapter.Operations))
}

// outdated reports a definition stored by a pack version that named its
// adapter before the general adapter kinds.
func (d *changesetDefinition) outdated() bool {
	switch d.Adapter.Kind {
	case adapterChangeset, adapterChangesetUndo, adapterHandoff:
		return false
	}
	return true
}

func packUpdateNeeded(packName string) error {
	return fmt.Errorf("Update the %s pack to continue. An admin can do this at Admin, Settings, Packs.", packName)
}

func adapterRole(kind string, operations int) string {
	switch kind {
	case adapterChangeset, adapterChangesetUndo, adapterHandoff:
		return kind
	}
	roles := legacyAdapterRoles()[kind]
	switch {
	case roles[adapterChangesetUndo] && (operations == 0 || !roles[adapterChangeset]):
		return adapterChangesetUndo
	case roles[adapterChangeset]:
		return adapterChangeset
	case roles[adapterHandoff]:
		return adapterHandoff
	}
	return ""
}

// builtinPackIndex is the embedded list of built-in packs. Each pack maps
// the old adapter names in its actions' legacyKinds to the adapter kinds that
// claim them. The binary knows it with no packs folder.
type builtinPackIndex struct {
	Packs map[string]struct {
		LegacyKinds map[string][]string `json:"legacyKinds"`
	} `json:"packs"`
}

var builtinPacks = sync.OnceValue(func() builtinPackIndex {
	var index builtinPackIndex
	if err := json.Unmarshal(assets.BuiltinPacks, &index); err != nil {
		panic("assets/packs/builtin.json: " + err.Error())
	}
	return index
})

func builtinPackIDs() []string {
	return slices.Sorted(maps.Keys(builtinPacks().Packs))
}

func legacyAdapterRoles() map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for _, pack := range builtinPacks().Packs {
		for name, roles := range pack.LegacyKinds {
			if out[name] == nil {
				out[name] = map[string]bool{}
			}
			for _, role := range roles {
				out[name][role] = true
			}
		}
	}
	return out
}

type changesetRuntime struct {
	packID, packName string
	baseURL          string
	readPrefix       string
	pathDefaults     *jsObj
	graphjinEndpoint string
	token            string
	keyName          string
	rootPrefix       string
	roles            map[string]string
	receipt          *changesetReceipt
	controls         *packs.Controls
	privateHosts     bool
}

type changesetChangeRow struct {
	entityRef string
	path      *jsObj
	query     *jsObj
	body      any
}

type changesetChangePayload struct {
	operation      string
	scope          *jsObj
	rows           []changesetChangeRow
	idempotencyKey string
	autoRuleID     string
}

type changesetStoredRow struct {
	id, entityRef, operationID string
	path, query                *jsObj
	before, after, expected    *jsObj
	status                     string
	reconciled                 *jsObj
}

type packDomainControl struct {
	caps        map[string]float64
	autoExecute bool
}

func parseChangesetDefinition(raw []byte) (*changesetDefinition, bool) {
	var probe struct {
		Kind    any `json:"kind"`
		Domain  any `json:"domain"`
		Adapter any `json:"adapter"`
	}
	if json.Unmarshal(raw, &probe) != nil {
		return nil, false
	}
	adapter, _ := probe.Adapter.(map[string]any)
	_, kindOK := probe.Kind.(string)
	_, domainOK := probe.Domain.(string)
	if _, adapterOK := adapter["kind"].(string); !kindOK || !domainOK || !adapterOK {
		return nil, false
	}
	var def changesetDefinition
	if json.Unmarshal(raw, &def) != nil || def.role() == "" {
		return nil, false
	}
	return &def, true
}

// actionPackID is the id of the installed pack that declares an action kind.
func (a *API) actionPackID(ctx context.Context, orgID, kind string) (string, error) {
	var packID string
	err := a.DB.QueryRow(ctx, `
		select i.pack_id from pack_artifact p join pack_install i on i.id = p.pack_install_id
		 where p.org_id = $1 and p.artifact_kind = 'action' and p.target_ref = $2 and i.status = 'installed'
		 order by i.created_at desc limit 1`, orgID, kind).Scan(&packID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errors.New("This action belongs to no installed pack. Install the pack again, then retry.")
	}
	return packID, err
}

// changesetDefinitionFor is the stored definition of an action kind when it
// uses a changeset or handoff adapter.
func (a *API) changesetDefinitionFor(ctx context.Context, orgID, kind string) (*changesetDefinition, error) {
	if packs.IsCoreActionKind(kind) {
		return nil, nil
	}
	var raw []byte
	err := a.DB.QueryRow(ctx, `select definition from pack_action_definition where org_id = $1 and kind = $2 and enabled limit 1`,
		orgID, kind).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	def, _ := parseChangesetDefinition(raw)
	return def, nil
}

func (a *API) packChangesetDefinitions(ctx context.Context, orgID, packID string) ([]changesetDefinition, error) {
	rows, err := a.DB.Query(ctx, `
		select d.definition from pack_action_definition d
		 where d.org_id = $1 and d.enabled and exists (
		   select 1 from pack_artifact p join pack_install i on i.id = p.pack_install_id
		    where p.org_id = d.org_id and p.artifact_kind = 'action' and p.target_ref = d.kind and i.pack_id = $2)`, orgID, packID)
	if err != nil {
		return nil, err
	}
	raws, err := pgx.CollectRows(rows, pgx.RowTo[[]byte])
	if err != nil {
		return nil, err
	}
	var out []changesetDefinition
	for _, raw := range raws {
		if def, ok := parseChangesetDefinition(raw); ok && def.role() == adapterChangeset {
			out = append(out, *def)
		}
	}
	return out, nil
}

func (a *API) changesetOperationInPack(ctx context.Context, orgID, packID, packName, name string) (*changesetDefinition, *changesetOperation, error) {
	defs, err := a.packChangesetDefinitions(ctx, orgID, packID)
	if err != nil {
		return nil, nil, err
	}
	for i := range defs {
		if op, ok := defs[i].Adapter.Operations[name]; ok {
			if defs[i].outdated() {
				return nil, nil, packUpdateNeeded(packName)
			}
			return &defs[i], &op, nil
		}
	}
	return nil, nil, fmt.Errorf("%s operation %s is not installed", packName, name)
}

func bundleSource(bundle *packs.Bundle, name string) map[string]any {
	for _, art := range bundle.Artifacts {
		if art.Kind == packs.KindSource && packString(art.Record()["name"]) == name {
			return art.Record()
		}
	}
	return nil
}

// packInstallInputs is the stored install configuration over the declared
// input defaults.
func packInstallInputs(bundle *packs.Bundle, config map[string]any) map[string]any {
	out := map[string]any{}
	for _, in := range bundle.Manifest.Inputs {
		if in.Default != nil {
			out[in.Key] = in.Default
		}
	}
	for k, v := range config {
		if !strings.HasPrefix(k, "_") {
			out[k] = v
		}
	}
	return out
}

func renderPathTemplate(template string, inputs map[string]any) (string, error) {
	var missing error
	out := packInlineTemplate.ReplaceAllStringFunc(template, func(m string) string {
		key := strings.TrimSpace(m[2 : len(m)-2])
		v, ok := inputs[key]
		if !ok && missing == nil {
			missing = fmt.Errorf("missing template input %s", key)
		}
		return encodeURIComponent(jsValueString(v))
	})
	return out, missing
}

type installedPack struct {
	id, name string
	bundle   *packs.Bundle
	config   map[string]any
	inputs   map[string]any
}

func (a *API) loadInstalledPack(ctx context.Context, orgID, packID string) (*installedPack, error) {
	var rawConfig []byte
	var version string
	err := a.DB.QueryRow(ctx, `
		select config, version from pack_install
		 where org_id = $1 and pack_id = $2 and status = 'installed'
		 order by created_at desc limit 1`, orgID, packID).Scan(&rawConfig, &version)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("The %s pack is not installed. Install it, then retry.", packID)
	}
	if err != nil {
		return nil, err
	}
	bundle, err := packBundle(orgID, packID, version)
	if err != nil {
		return nil, err
	}
	config := map[string]any{}
	_ = json.Unmarshal(rawConfig, &config)
	if config == nil {
		config = map[string]any{}
	}
	return &installedPack{id: packID, name: bundle.Manifest.Metadata.Name, bundle: bundle, config: config,
		inputs: packInstallInputs(bundle, config)}, nil
}

// loadChangesetRuntime reads the API source and the stored configuration for
// the definition that runs a change.
func (a *API) loadChangesetRuntime(ctx context.Context, orgID string, pack *installedPack, def *changesetDefinition) (*changesetRuntime, error) {
	name, inputs := pack.name, pack.inputs
	source := bundleSource(pack.bundle, def.Adapter.Source)
	if source == nil || source["kind"] != "api" {
		return nil, fmt.Errorf("%s changes can go only to a declared API source of the pack", name)
	}
	var graphqlURL string
	runtime, _ := pack.config["_runtime"].(map[string]any)
	if selection, _ := runtime["source"].(map[string]any); selection != nil {
		selected, err := a.resolveSelectedPackSource(ctx, orgID, selection)
		if err != nil {
			return nil, err
		}
		graphqlURL = selected.GraphqlURL
	} else {
		var fallback *string
		err := a.DB.QueryRow(ctx, `
			select graphql_url from data_source where org_id = $1 and enabled
			 order by is_default desc, created_at limit 1`, orgID).Scan(&fallback)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		graphqlURL = deref(fallback)
	}
	if graphqlURL == "" {
		return nil, fmt.Errorf("The %s connection is unavailable. Check the pack's data source, then retry.", name)
	}
	store, err := secrets.Read(a.SecretsDir)
	if err != nil {
		return nil, err
	}
	values := map[string]string{}
	for _, s := range pack.bundle.Manifest.Secrets {
		values[s.Key] = store["pack."+pack.id][secretEnvKey(s.Key)]
	}
	keyName, token, err := changesetAuthFor(pack.id, name, source, inputs, values)
	if err != nil {
		return nil, err
	}
	if token == "" {
		return nil, fmt.Errorf("%s has no access token. Add the token in the pack settings, then retry.", name)
	}
	base, err := packValue(source["base_url"], inputs, nil)
	if err != nil {
		return nil, err
	}
	baseURL, err := url.Parse(strings.TrimRight(jsValueString(base), "/"))
	if err != nil || (baseURL.Scheme != "http" && baseURL.Scheme != "https") || baseURL.Host == "" || baseURL.User != nil {
		return nil, fmt.Errorf("%s needs a web address for its API source. Check the pack settings, then retry.", name)
	}
	prefix, err := renderPathTemplate(def.Adapter.ReadPrefix, inputs)
	if err != nil {
		return nil, err
	}
	defaults := emptyJSObj()
	for _, k := range slices.Sorted(maps.Keys(def.Adapter.PathDefaults)) {
		v, err := packValue(def.Adapter.PathDefaults[k], inputs, nil)
		if err != nil {
			return nil, err
		}
		defaults.set(k, v)
	}
	executor, _ := source["executor"].(map[string]any)
	return &changesetRuntime{
		packID:           pack.id,
		packName:         name,
		baseURL:          baseURL.String(),
		readPrefix:       prefix,
		pathDefaults:     defaults,
		graphjinEndpoint: graphjinGraphQLEndpoint(graphqlURL),
		token:            token,
		keyName:          keyName,
		rootPrefix:       packString(executor["root_prefix"]),
		roles:            def.Adapter.Roles,
		receipt:          def.Adapter.Receipt,
		controls:         pack.bundle.Controls,
		privateHosts:     packHostFromAdmin(pack.bundle, source, "base_url", pack.config),
	}, nil
}

// errKeyWithoutHeader is the pack author's fault: an api_key source with no
// key_name. Core logs it and shows a person a message without field names.
var errKeyWithoutHeader = errors.New("the api_key auth of the source has no key_name")

// changesetAuthFor is changesetAuth with a message for a person: the fault
// of the pack author goes to the log with its field names.
func changesetAuthFor(packID, packName string, source, inputs map[string]any, values map[string]string) (string, string, error) {
	keyName, token, err := changesetAuth(source, inputs, values)
	if errors.Is(err, errKeyWithoutHeader) {
		log.Printf("[packs] %s: %v", packID, err)
		return "", "", fmt.Errorf("The %s pack cannot send its access key to its service. Ask the pack's publisher for a fixed version.", packName)
	}
	return keyName, token, err
}

// changesetAuth gives the header name and the secret that a change sends on
// its reads. An empty name means a bearer token.
func changesetAuth(source, inputs map[string]any, values map[string]string) (string, string, error) {
	auth, _ := source["auth"].(map[string]any)
	keyName, raw := "", any(nil)
	in, _ := auth["key_in"].(string)
	switch {
	case auth["type"] == "bearer":
		raw = auth["token"]
	case auth["type"] == "api_key" && cmpOr(in, "header") == "header":
		keyName, _ = auth["key_name"].(string)
		if keyName = strings.TrimSpace(keyName); keyName == "" {
			return "", "", errKeyWithoutHeader
		}
		raw = auth["key_value"]
	default:
		return "", "", nil
	}
	resolved, err := packValue(raw, inputs, values)
	if err != nil {
		return "", "", err
	}
	return keyName, jsValueString(resolved), nil
}

var changesetPathParam = regexp.MustCompile(`\{([^}]+)\}`)

func changesetReadURL(rt *changesetRuntime, template string, path *jsObj) (string, error) {
	var missing []string
	resolved := changesetPathParam.ReplaceAllStringFunc(template, func(m string) string {
		key := m[1 : len(m)-1]
		v := jsLookup(path, key)
		_, undef := v.(jsUndefined)
		if v == nil || undef || strings.TrimSpace(jsTemplate(v)) == "" {
			if !slices.Contains(missing, key) {
				missing = append(missing, key)
			}
			return ""
		}
		return encodeURIComponent(jsTemplate(v))
	})
	if len(missing) > 0 {
		return "", fmt.Errorf("%s read path is missing %s", rt.packName, strings.Join(missing, ", "))
	}
	return rt.baseURL + rt.readPrefix + resolved, nil
}

func changesetSearchParams(query *jsObj) string {
	var parts []string
	if query == nil {
		return ""
	}
	for _, key := range query.ordered() {
		value := query.vals[key]
		if value == nil {
			continue
		}
		if list, ok := value.([]any); ok {
			for _, item := range list {
				parts = append(parts, url.QueryEscape(key)+"="+url.QueryEscape(jsTemplate(item)))
			}
			continue
		}
		parts = append(parts, url.QueryEscape(key)+"="+url.QueryEscape(jsTemplate(value)))
	}
	return strings.Join(parts, "&")
}

// changesetClient reads only through the egress guard, and a redirect comes
// back as the reply, so a read cannot leave the declared source.
var changesetClient = packProbeClient

func changesetGet(ctx context.Context, rt *changesetRuntime, target string, timeout time.Duration) (int, any, error) {
	base, errBase := url.Parse(rt.baseURL)
	read, errRead := url.Parse(target)
	if errBase != nil || errRead != nil || read.Scheme != base.Scheme || read.Host != base.Host || read.User != nil {
		return 0, nil, fmt.Errorf("%s reads only from the address of its API source", rt.packName)
	}
	ctx, cancel := context.WithTimeout(withPackPrivateHosts(ctx, rt.privateHosts), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return 0, nil, err
	}
	if rt.keyName != "" {
		req.Header.Set(rt.keyName, rt.token)
	} else {
		req.Header.Set("authorization", "Bearer "+rt.token)
	}
	resp, err := changesetClient.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("fetch failed: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, changesetMaxResponseBytes+1))
	if err != nil {
		return 0, nil, err
	}
	if len(raw) > changesetMaxResponseBytes {
		return 0, nil, fmt.Errorf("%s sent a reply that is too large for OpenNeko to read. OpenNeko changed nothing.", rt.packName)
	}
	if len(raw) == 0 {
		return resp.StatusCode, nil, nil
	}
	if parsed, err := jsParse(raw); err == nil {
		return resp.StatusCode, parsed, nil
	}
	return resp.StatusCode, string(raw), nil
}

func assertChangesetIdentity(rt *changesetRuntime, id *changesetIdentity, path *jsObj, body any) error {
	want := jsScalarNumber(jsLookup(path, id.PathParam))
	if _, undef := jsLookup(path, id.PathParam).(jsUndefined); undef {
		want = math.NaN()
	}
	steps := strings.Split(id.BodyField, ".")
	holder := body
	for _, step := range steps[:len(steps)-1] {
		holder = jsLookup(holder, step)
	}
	if !isSafeInteger(want) || want < 1 || !jsIsRecord(holder) || !jsIdentical(jsLookup(holder, steps[len(steps)-1]), want) {
		return fmt.Errorf("%s %s update requires %s to match the positive %s path %s", rt.packName, id.Label, id.BodyField, id.Label, id.PathParam)
	}
	return nil
}

// changesetRowRef names the record of a row from what core reads and
// writes: the lookup keys, the identity field of the record read back, or
// the path. A row with none of these gets the record label of the operation.
func changesetRowRef(op *changesetOperation, row changesetChangeRow, before *jsObj) string {
	var parts []string
	add := func(v any) {
		switch v.(type) {
		case string, float64:
			if s := strings.TrimSpace(jsTemplate(v)); s != "" {
				parts = append(parts, s)
			}
		}
	}
	after := changesetExpectedAfterImage(op, row.body)
	switch {
	case op.Lookup != nil:
		if items, _ := after.([]any); len(items) == 1 {
			for _, key := range op.Lookup.Keys {
				add(jsLookup(items[0], key))
			}
		}
	case op.EntityIDField != "" && before != nil && before.vals[op.EntityIDField] != nil:
		add(before.vals[op.EntityIDField])
	case op.Identity != nil:
		add(jsLookup(row.path, op.Identity.PathParam))
	case op.ReadPath != "" && op.Effect != "create":
		for _, m := range changesetPathParam.FindAllStringSubmatch(op.ReadPath, -1) {
			add(jsLookup(row.path, m[1]))
		}
	case op.Effect == "create" && op.EntityIDField != "":
		add(jsLookup(after, op.EntityIDField))
	}
	if len(parts) == 0 && op.EntityIDField != "" {
		if ids := slices.Compact(slices.Sorted(slices.Values(jsFieldValues(after, op.EntityIDField)))); len(ids) == 1 {
			add(ids[0])
		}
	}
	if len(parts) == 0 {
		label := strings.TrimSpace(op.RecordLabel)
		if label == "" {
			label = "record"
		}
		return factValue("1 " + label)
	}
	return factValue(strings.Join(parts, " "))
}

// changesetPercentFields lists the fields of a row whose unit is percent.
// A field whose unit another field picks counts as percent when the record
// that core read or any part of the body picks percent.
func changesetPercentFields(op *changesetOperation, before, body any) []string {
	var out []string
	for _, field := range slices.Sorted(maps.Keys(op.Units)) {
		u := op.Units[field]
		percent := u.Unit == "percent"
		if u.UnitBy != nil {
			for _, v := range append(jsFieldValues(body, u.UnitBy.Field), jsFieldValues(before, u.UnitBy.Field)...) {
				percent = percent || u.UnitBy.Values[v] == "percent"
			}
		}
		if percent {
			out = append(out, field)
		}
	}
	return out
}

// changesetExposure is the money that a change moves: for each row and each
// field whose unit is money, the change from the record that core read to
// the body, item by item. A delete moves the money of the record it removes.
func changesetExposure(op *changesetOperation, rows []packs.ChangeRow) (float64, error) {
	total := 0.0
	for _, row := range rows {
		for _, field := range slices.Sorted(maps.Keys(op.Units)) {
			u := op.Units[field]
			picked, money := false, false
			if u.UnitBy != nil {
				for _, v := range append(jsFieldValues(row.AfterImage, u.UnitBy.Field), jsFieldValues(row.BeforeImage, u.UnitBy.Field)...) {
					unit, ok := u.UnitBy.Values[v]
					picked, money = picked || ok, money || unit == "money"
				}
			}
			if !money && (picked || u.Unit != "money") {
				continue
			}
			w := moneyWalk{field: field, key: op.EntityIDField, in: u.In}
			var moved float64
			var err error
			if op.Effect == "delete" {
				var found bool
				if moved, found, err = w.sum(row.BeforeImage); err == nil && !found {
					moved, _, err = w.sum(row.AfterImage)
				}
			} else {
				moved, err = w.diff(row.BeforeImage, row.AfterImage)
			}
			if err != nil {
				return 0, err
			}
			total += moved
		}
	}
	return total, nil
}

var plainDecimal = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)

type moneyWalk struct {
	field, key string
	in         []changesetMoneyList
}

func (w moneyWalk) listOf(name string) *changesetMoneyList {
	for i := range w.in {
		if w.in[i].List == name {
			return &w.in[i]
		}
	}
	return nil
}

func (l *changesetMoneyList) holds(item any) bool {
	if l == nil {
		return false
	}
	if l.Key == "" {
		return true
	}
	o := asJSObj(item)
	return o != nil && o.vals[l.Key] != nil && slices.Contains(l.Codes, jsValueString(o.vals[l.Key]))
}

func (w moneyWalk) counts(held bool) bool { return len(w.in) == 0 || held }

func (w moneyWalk) value(v any) (float64, error) {
	if v == nil {
		return 0, nil
	}
	text := jsValueString(v)
	if !plainDecimal.MatchString(text) {
		return 0, fmt.Errorf("OpenNeko cannot read the %s value %q as a plain number. Write money with digits and one dot only, such as 1250.50, and retry.", w.field, cutUTF16(text, 40))
	}
	return strconv.ParseFloat(text, 64)
}

func (w moneyWalk) sum(v any) (float64, bool, error) { return w.sumIn(v, nil, false) }

func (w moneyWalk) sumIn(v any, l *changesetMoneyList, held bool) (float64, bool, error) {
	total, found := 0.0, false
	if list, ok := v.([]any); ok {
		for _, item := range list {
			n, f, err := w.sumIn(item, nil, l.holds(item))
			if err != nil {
				return 0, false, err
			}
			total, found = total+n, found || f
		}
		return total, found, nil
	}
	o := asJSObj(v)
	if o == nil {
		return 0, false, nil
	}
	for _, k := range o.ordered() {
		if k == w.field {
			if !w.counts(held) {
				continue
			}
			n, err := w.value(o.vals[k])
			if err != nil {
				return 0, false, err
			}
			total, found = total+math.Abs(n), true
			continue
		}
		n, f, err := w.sumIn(o.vals[k], w.listOf(k), false)
		if err != nil {
			return 0, false, err
		}
		total, found = total+n, found || f
	}
	return total, found, nil
}

func (w moneyWalk) diff(before, after any) (float64, error) {
	return w.diffIn(before, after, nil, false)
}

func (w moneyWalk) diffIn(before, after any, l *changesetMoneyList, held bool) (float64, error) {
	bl, bIsList := before.([]any)
	al, aIsList := after.([]any)
	if bIsList || aIsList {
		if before != nil && after != nil && bIsList != aIsList {
			b, _, err := w.sumIn(before, l, false)
			if err != nil {
				return 0, err
			}
			a, _, err := w.sumIn(after, l, false)
			return a + b, err
		}
		if l != nil && l.Key != "" {
			return w.diffKeyed(bl, al, l)
		}
		return w.diffList(bl, al, l)
	}
	ao := asJSObj(after)
	if ao == nil {
		return 0, nil
	}
	bo := asJSObj(before)
	total := 0.0
	for _, k := range ao.ordered() {
		var prior any
		var had bool
		if bo != nil {
			prior, had = bo.vals[k]
		}
		if k != w.field {
			n, err := w.diffIn(prior, ao.vals[k], w.listOf(k), false)
			if err != nil {
				return 0, err
			}
			total += n
			continue
		}
		if !w.counts(held) {
			continue
		}
		a, err := w.value(ao.vals[k])
		if err != nil {
			return 0, err
		}
		b := 0.0
		if had {
			if b, err = w.value(prior); err != nil {
				return 0, err
			}
		}
		total += math.Abs(a - b)
	}
	return total, nil
}

// diffKeyed pairs the items of a keyed list by their key, as a store merges
// them: an item that the body leaves out stays as it was.
func (w moneyWalk) diffKeyed(before, after []any, l *changesetMoneyList) (float64, error) {
	total := 0.0
	for _, item := range after {
		var prior any
		if o := asJSObj(item); o != nil {
			for _, b := range before {
				if bo := asJSObj(b); bo != nil && jsValueString(bo.vals[l.Key]) == jsValueString(o.vals[l.Key]) {
					prior = b
					break
				}
			}
		}
		n, err := w.diffIn(prior, item, nil, l.holds(item))
		if err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}

func (w moneyWalk) diffList(before, after []any, l *changesetMoneyList) (float64, error) {
	keys := func(list []any) []string {
		if w.key == "" {
			return nil
		}
		out := make([]string, len(list))
		for i, item := range list {
			o := asJSObj(item)
			if o == nil || o.vals[w.key] == nil || slices.Contains(out[:i], jsValueString(o.vals[w.key])) {
				return nil
			}
			out[i] = jsValueString(o.vals[w.key])
		}
		return out
	}
	pairs := map[int]int{}
	bk, ak := keys(before), keys(after)
	if bk != nil && ak != nil {
		for i, k := range ak {
			if j := slices.Index(bk, k); j >= 0 {
				pairs[i] = j
			}
		}
	} else {
		for i := range min(len(before), len(after)) {
			pairs[i] = i
		}
	}
	total, matched := 0.0, map[int]bool{}
	for i, item := range after {
		var n float64
		var err error
		if j, ok := pairs[i]; ok {
			matched[j] = true
			n, err = w.diffIn(before[j], item, nil, l.holds(item))
		} else {
			n, _, err = w.sumIn(item, nil, l.holds(item))
		}
		if err != nil {
			return 0, err
		}
		total += n
	}
	for j, item := range before {
		if matched[j] {
			continue
		}
		n, _, err := w.sumIn(item, nil, l.holds(item))
		if err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}

// jsFieldValues is the text of each value of the field name at any depth.
func jsFieldValues(v any, name string) []string {
	var out []string
	switch x := v.(type) {
	case []any:
		for _, item := range x {
			out = append(out, jsFieldValues(item, name)...)
		}
	default:
		if o := asJSObj(v); o != nil {
			for _, k := range o.ordered() {
				if k == name {
					out = append(out, strings.TrimSpace(jsValueString(o.vals[k])))
				}
				out = append(out, jsFieldValues(o.vals[k], name)...)
			}
		}
	}
	return out
}

// changesetBodyShape refuses a body field that the operation does not
// declare, so that no money can travel in a field that core does not count.
// The shape covers the whole body: beside bodyKey, no field may travel. A
// field that holds fields passes only when the operation declares its inner
// fields, or names it in noMoney.
func changesetBodyShape(op *changesetOperation, packName string, body any) error {
	if len(op.BodyFields) == 0 && len(op.NoMoney) == 0 {
		return nil
	}
	if list, ok := body.([]any); ok {
		for _, item := range list {
			if err := changesetBodyShape(op, packName, item); err != nil {
				return err
			}
		}
		return nil
	}
	if op.BodyKey != "" {
		if o := asJSObj(body); o != nil {
			for _, k := range o.ordered() {
				if k != op.BodyKey {
					return bodyFieldRefused(packName, k)
				}
			}
		}
	}
	o := asJSObj(changesetExpectedAfterImage(op, body))
	if o == nil {
		return nil
	}
	if items, ok := o.vals["items"].([]any); ok && len(o.vals) == 1 {
		return changesetBodyShape(op, packName, items)
	}
	return bodyShape{op: op, packName: packName}.check(o, "", "")
}

func bodyFieldRefused(packName, path string) error {
	return fmt.Errorf("The %s change cannot carry the field %s. Leave it out and retry.", packName, path)
}

type bodyShape struct {
	op       *changesetOperation
	packName string
}

func (s bodyShape) declared(path string) bool {
	return slices.Contains(s.op.BodyFields, path) || s.inner(path)
}

func (s bodyShape) inner(path string) bool {
	return slices.ContainsFunc(s.op.BodyFields, func(f string) bool { return strings.HasPrefix(f, path+".") })
}

// listedMoney is false for a money field that counts only in named lists,
// when it is not in one of them.
func (s bodyShape) listedMoney(field, list string) bool {
	u, ok := s.op.Units[field]
	if !ok || len(u.In) == 0 {
		return true
	}
	return slices.ContainsFunc(u.In, func(l changesetMoneyList) bool { return l.List == list })
}

func bodyScalar(v any) bool {
	switch v.(type) {
	case []any:
		return false
	}
	return asJSObj(v) == nil
}

func (s bodyShape) check(o *jsObj, prefix, list string) error {
	for _, k := range o.ordered() {
		path := k
		if prefix != "" {
			path = prefix + "." + k
		}
		if slices.Contains(s.op.NoMoney, path) {
			continue
		}
		if !s.declared(path) || !s.listedMoney(k, list) {
			return bodyFieldRefused(s.packName, path)
		}
		v := o.vals[k]
		if inner := asJSObj(v); inner != nil {
			if !s.inner(path) {
				return bodyFieldRefused(s.packName, path)
			}
			if err := s.check(inner, path, ""); err != nil {
				return err
			}
			continue
		}
		items, isList := v.([]any)
		if !isList || !slices.ContainsFunc(items, func(item any) bool { return !bodyScalar(item) }) {
			continue
		}
		if !s.inner(path) {
			return bodyFieldRefused(s.packName, path)
		}
		for _, item := range items {
			inner := asJSObj(item)
			if inner == nil {
				if !bodyScalar(item) {
					return bodyFieldRefused(s.packName, path)
				}
				continue
			}
			if err := s.check(inner, path, k); err != nil {
				return err
			}
		}
	}
	return nil
}

func changesetExpectedAfterImage(op *changesetOperation, body any) any {
	if op.BodyKey != "" && jsIsRecord(body) {
		if v, ok := asJSObj(body).vals[op.BodyKey]; ok {
			return v
		}
	}
	return body
}

// readChangesetEntity reads the current image of the entity a row changes.
// A nil result means the source holds no such entity.
func readChangesetEntity(ctx context.Context, rt *changesetRuntime, op *changesetOperation, path, query *jsObj, body any) (*jsObj, error) {
	if op.Identity != nil {
		if err := assertChangesetIdentity(rt, op.Identity, path, body); err != nil {
			return nil, err
		}
	}
	if op.ReadPath == "" {
		return nil, nil
	}
	target, err := changesetReadURL(rt, op.ReadPath, path)
	if err != nil {
		return nil, err
	}
	lookup := op.Lookup
	var wanted *jsObj
	if lookup != nil {
		items, _ := changesetExpectedAfterImage(op, body).([]any)
		if len(items) == 1 {
			wanted = asJSObj(items[0])
		}
		for _, key := range lookup.Keys {
			if s, _ := jsLookup(wanted, key).(string); wanted == nil || strings.TrimSpace(s) == "" {
				return nil, fmt.Errorf("%s rows require exactly one %s with %s", rt.packName, lookup.Label, strings.Join(lookup.Keys, " and "))
			}
		}
		query = emptyJSObj()
		for index, key := range lookup.Keys {
			for _, q := range lookup.Query {
				var value any = q.Value
				switch q.Value {
				case "{key}":
					value = key
				case "{value}":
					value = wanted.vals[key]
				}
				query.set(strings.ReplaceAll(q.Name, "{n}", strconv.Itoa(index)), value)
			}
		}
	}
	if params := changesetSearchParams(query); params != "" {
		target += "?" + params
	}
	status, reply, err := changesetGet(ctx, rt, target, 15*time.Second)
	if err != nil {
		return nil, err
	}
	if status == http.StatusNotFound {
		if op.Identity != nil {
			return nil, fmt.Errorf("%s %s update requires an existing %s", rt.packName, op.Identity.Label, op.Identity.Label)
		}
		return nil, nil
	}
	if status < 200 || status > 299 {
		log.Printf("[packs] %s read %s: HTTP %d", rt.packID, target, status)
		return nil, fmt.Errorf("OpenNeko could not read the current record in %s, so it changed nothing. Check the pack's access, then retry.", rt.packName)
	}
	if lookup != nil {
		label := strings.ReplaceAll(lookup.Label, " ", "-")
		items, ok := jsLookup(reply, lookup.Collection).([]any)
		if !jsIsRecord(reply) || !ok {
			return nil, fmt.Errorf("%s %s read returned an invalid collection", rt.packName, label)
		}
		mismatch := len(items) > 1
		for _, it := range items {
			for _, key := range lookup.Keys {
				if !jsIsRecord(it) || !jsIdentical(jsLookup(it, key), wanted.vals[key]) {
					mismatch = true
				}
			}
		}
		if mismatch {
			return nil, fmt.Errorf("%s %s read did not uniquely match the requested %s", rt.packName, label, strings.Join(lookup.Keys, " and "))
		}
		if len(items) == 0 {
			return nil, nil
		}
		return asJSObj(items[0]), nil
	}
	if o := asJSObj(reply); o != nil {
		return o, nil
	}
	return jsObjOf("value", reply), nil
}

func (m *changesetMatch) holds(got *jsObj, expected any) bool {
	want := m.Value
	if m.Expected != "" {
		want = jsLookup(expected, m.Expected)
	}
	return jsIdentical(jsLookup(got, m.Read), want)
}

func (r *changesetRule) holds(got *jsObj, expected any) bool {
	switch {
	case r.Equals != nil:
		return r.Equals.holds(got, expected)
	case r.NotEquals != nil:
		return !r.NotEquals.holds(got, expected)
	case len(r.AnyOf) > 0:
		for i := range r.AnyOf {
			if r.AnyOf[i].holds(got, expected) {
				return true
			}
		}
		return false
	case r.AnyItem != nil:
		text, _ := jsFindStringField(expected, r.AnyItem.Field)
		if text == "" {
			return false
		}
		list, _ := got.vals[r.AnyItem.Read].([]any)
		for _, item := range list {
			if found, ok := jsFindStringField(item, r.AnyItem.Field); ok && found == text {
				return true
			}
		}
		return false
	case r.EachItem != nil:
		items, ok := got.vals[r.EachItem.Read].([]any)
		if !ok || len(items) == 0 {
			return false
		}
		want, present := jsField(expected, r.EachItem.Expected)
		if !present {
			return true
		}
		wantList, ok := want.([]any)
		if !ok || len(wantList) == 0 {
			return false
		}
		for _, w := range wantList {
			wo := asJSObj(w)
			if wo == nil {
				return false
			}
			found := slices.ContainsFunc(items, func(item any) bool {
				if !jsIsRecord(item) {
					return false
				}
				for _, key := range r.EachItem.Keys {
					if !jsIdentical(jsLookup(item, key), jsLookup(wo, key)) {
						return false
					}
				}
				return true
			})
			if !found {
				return false
			}
		}
		return true
	}
	return jsDeepContains(got, expected)
}

// changesetConfirmed reports whether the read after the write proves the
// write, by the operation's declared confirm rules. For an operation with a
// lookup, each item of a list body must hold.
func changesetConfirmed(op *changesetOperation, reconciled *jsObj, expected any) bool {
	if op.ReadPath == "" {
		return true
	}
	if op.Effect == "delete" {
		return reconciled == nil
	}
	if reconciled == nil {
		return false
	}
	rules := []changesetRule{{Contains: true}}
	if c := op.Confirm; c != nil {
		if exp := asJSObj(expected); exp != nil && (len(c.Ignore) > 0 || len(c.Map) > 0) {
			next := emptyJSObj()
			for _, k := range exp.ordered() {
				if slices.Contains(c.Ignore, k) {
					continue
				}
				v := exp.vals[k]
				if mapped, ok := c.Map[k][jsTemplate(v)]; ok {
					v = mapped
				}
				next.set(k, v)
			}
			expected = next
		}
		if len(c.Rules) > 0 {
			rules = c.Rules
		}
	}
	wanted := []any{expected}
	if list, ok := expected.([]any); ok && op.Lookup != nil {
		wanted = list
	}
	keyed, kinds := changesetKeyedLists(op), changesetCompareKinds(op)
	for _, want := range wanted {
		for i := range rules {
			if rules[i].Contains && !keyed.contains(reconciled, want, kinds) || !rules[i].Contains && !rules[i].holds(reconciled, want) {
				return false
			}
		}
	}
	return true
}

func changesetResponseEntityID(value any, field string) any {
	if list, ok := value.([]any); ok {
		for _, child := range list {
			if found := changesetResponseEntityID(child, field); found != nil {
				return found
			}
		}
		return nil
	}
	obj := asJSObj(value)
	if obj == nil {
		return nil
	}
	switch direct := obj.vals[field].(type) {
	case string, float64:
		return direct
	}
	for _, k := range obj.ordered() {
		if found := changesetResponseEntityID(obj.vals[k], field); found != nil {
			return found
		}
	}
	return nil
}

func changesetReconciledPath(op *changesetOperation, path *jsObj, response any) *jsObj {
	if op.ReadPath == "" {
		return path
	}
	next := cloneJSObj(path)
	for _, m := range changesetPathParam.FindAllStringSubmatch(op.ReadPath, -1) {
		key := m[1]
		if v, ok := next.vals[key]; ok && v != nil && strings.TrimSpace(jsTemplate(v)) != "" {
			continue
		}
		field := op.EntityIDField
		if field == "" {
			field = key
		}
		if value := changesetResponseEntityID(response, field); value != nil {
			next.set(key, value)
		}
	}
	return next
}

func changesetNormalizePath(rt *changesetRuntime, op *changesetOperation, path *jsObj) (*jsObj, error) {
	out := cloneJSObj(rt.pathDefaults)
	if out == nil {
		out = emptyJSObj()
	}
	if path != nil {
		for _, k := range path.ordered() {
			out.set(k, path.vals[k])
		}
	}
	for _, k := range out.ordered() {
		if !slices.Contains(op.NumericPathParams, k) {
			continue
		}
		n := jsScalarNumber(out.vals[k])
		if !isSafeInteger(n) || n < 1 {
			return nil, fmt.Errorf("%s path parameter %s must be a positive integer", rt.packName, k)
		}
		out.vals[k] = n
	}
	return out, nil
}

func changesetProjectBeforeImage(before, requested any) any {
	if _, ok := requested.([]any); ok {
		return before
	}
	req, bef := asJSObj(requested), asJSObj(before)
	if req == nil || bef == nil {
		return before
	}
	projected := emptyJSObj()
	for _, k := range req.ordered() {
		if v, ok := bef.vals[k]; ok {
			projected.set(k, changesetProjectBeforeImage(v, req.vals[k]))
		}
	}
	return projected
}

// changesetInverseBody is the body that puts the record back as it was
// before the change. An item of a keyed list that the record did not hold
// goes back to no value in the declared clear form; with no clear form, its
// label is in the second result.
func changesetInverseBody(inverse, original *changesetOperation, before, originalAfter, now *jsObj) (*jsObj, []string) {
	if inverse.Effect == "delete" {
		return emptyJSObj(), nil
	}
	requested := changesetExpectedAfterImage(original, originalAfter)
	var projected any
	var lost []string
	if _, ok := requested.([]any); ok {
		projected = []any{before}
	} else if r := asJSObj(requested); r != nil && len(r.vals) > 0 {
		projected = changesetProjectBeforeImage(before, requested)
		if p := asJSObj(projected); p != nil {
			lost = changesetKeyedLists(original).restore(p, before, r, now)
		}
	} else {
		projected = before
	}
	if inverse.BodyKey != "" {
		return jsObjOf(inverse.BodyKey, projected), lost
	}
	if o := asJSObj(projected); o != nil {
		return o, lost
	}
	return before, lost
}

type opKeyedList struct {
	field string
	list  changesetMoneyList
}

type keyedLists map[string]opKeyedList

// changesetKeyedLists is the lists of an operation whose items a key names,
// by list name.
func changesetKeyedLists(op *changesetOperation) keyedLists {
	out := keyedLists{}
	for _, field := range slices.Sorted(maps.Keys(op.Units)) {
		for _, l := range op.Units[field].In {
			if _, seen := out[l.List]; !seen && l.Key != "" {
				out[l.List] = opKeyedList{field: field, list: l}
			}
		}
	}
	return out
}

func (k opKeyedList) code(item any) string { return jsValueString(jsGet(item, k.list.Key)) }

func (k opKeyedList) label(code string) string {
	if label := strings.TrimSpace(k.list.Labels[code]); label != "" {
		return label
	}
	return plainWords(code)
}

// kind is the way the field of an item compares: as a number for a listed
// code, and as a date for a code whose unit is a date.
func (k opKeyedList) kind(code string, kinds map[string]string) func(string) string {
	return func(key string) string {
		switch {
		case key != k.field:
			return ""
		case slices.Contains(k.list.Codes, code):
			return "number"
		case kinds[code] == "date":
			return "date"
		}
		return ""
	}
}

func (k opKeyedList) find(items []any, code string) any {
	for _, item := range items {
		if k.code(item) == code {
			return item
		}
	}
	return nil
}

func (k opKeyedList) clearValue() (any, bool) {
	switch k.list.Clear {
	case "null":
		return nil, true
	case "empty":
		return "", true
	}
	return nil, false
}

func (k opKeyedList) cleared(v any) bool {
	_, ok := k.clearValue()
	return ok && emptyValue(v)
}

// baseline is before with each keyed item that the change sets and before
// does not hold filled in from its declared baseline field, so that the money
// limits count the move from the baseline. Before itself stays as it was.
func (k keyedLists) baseline(before, after any) any {
	if list, ok := after.([]any); ok {
		prior, isList := before.([]any)
		if !isList {
			return before
		}
		out := slices.Clone(prior)
		for i := range min(len(prior), len(list)) {
			out[i] = k.baseline(prior[i], list[i])
		}
		return out
	}
	bo, ao := asJSObj(before), asJSObj(after)
	if bo == nil || ao == nil {
		return before
	}
	out := emptyJSObj()
	for _, name := range bo.ordered() {
		out.set(name, bo.vals[name])
	}
	for _, name := range ao.ordered() {
		prior, had := bo.vals[name]
		l, keyed := k[name]
		items, isList := ao.vals[name].([]any)
		if !keyed || !isList || len(l.list.Baselines) == 0 {
			if had {
				out.set(name, k.baseline(prior, ao.vals[name]))
			}
			continue
		}
		stored, _ := prior.([]any)
		filled := slices.Clone(stored)
		for _, item := range items {
			code := l.code(item)
			from, declared := l.list.Baselines[code]
			if !declared {
				continue
			}
			if was := l.find(stored, code); was != nil && !emptyValue(jsGet(was, l.field)) {
				continue
			}
			value := bo.vals[from]
			if value == nil {
				value = jsGet(l.find(stored, from), l.field)
			}
			if emptyValue(value) {
				continue
			}
			filled = slices.DeleteFunc(filled, func(v any) bool { return l.code(v) == code })
			filled = append(filled, jsObjOf(l.list.Key, code, l.field, value))
		}
		out.set(name, filled)
	}
	return out
}

// restore sets each keyed list of projected to the items that the change
// set, as before held them, with the items that the system set with them.
// It returns the labels of the items that before did not hold and that no
// clear form can remove.
func (k keyedLists) restore(projected, before, requested, now *jsObj) []string {
	var lost []string
	for _, name := range requested.ordered() {
		l, keyed := k[name]
		items, isList := requested.vals[name].([]any)
		if !keyed || !isList {
			continue
		}
		prior, _ := jsGet(before, name).([]any)
		out := make([]any, 0, len(items))
		for _, item := range items {
			code := l.code(item)
			if code == "" {
				continue
			}
			if was := l.find(prior, code); was != nil {
				out = append(out, was)
			} else if value, ok := l.clearValue(); ok {
				out = append(out, jsObjOf(l.list.Key, jsGet(item, l.list.Key), l.field, value))
			} else {
				lost = append(lost, l.label(code))
			}
			held, _ := jsGet(now, name).([]any)
			for _, c := range l.list.With[code] {
				if l.find(items, c) != nil || l.find(out, c) != nil {
					continue
				}
				if was := l.find(prior, c); was != nil {
					out = append(out, was)
				} else if value, ok := l.clearValue(); ok && !emptyValue(jsGet(l.find(held, c), l.field)) {
					out = append(out, jsObjOf(l.list.Key, c, l.field, value))
				}
			}
		}
		projected.set(name, out)
	}
	return lost
}

// clearWith is a copy of body with each cleared item of a keyed list in the
// declared clear form, and the clear form of each item that the system set
// with it and that the record still holds.
func (k keyedLists) clearWith(op *changesetOperation, body any, before *jsObj) any {
	if body == nil {
		return nil
	}
	out, err := jsParse([]byte(jsStringify(body, false)))
	if err != nil {
		return body
	}
	ao := asJSObj(changesetExpectedAfterImage(op, out))
	if ao == nil {
		return out
	}
	for _, name := range ao.ordered() {
		l, keyed := k[name]
		items, isList := ao.vals[name].([]any)
		clear, clearable := l.clearValue()
		if !keyed || !isList || !clearable {
			continue
		}
		stored, _ := jsGet(before, name).([]any)
		for _, item := range items {
			o := asJSObj(item)
			if o == nil || !emptyValue(o.vals[l.field]) {
				continue
			}
			o.set(l.field, clear)
			for _, c := range l.list.With[l.code(item)] {
				if l.find(items, c) == nil && !emptyValue(jsGet(l.find(stored, c), l.field)) {
					items = append(items, jsObjOf(l.list.Key, c, l.field, clear))
				}
			}
		}
		ao.set(name, items)
	}
	return out
}

// settled is after with each cleared money item set to the value that the
// record then shows: its baseline, or no value. The limits count a removed
// special price as the move back to the price.
func (k keyedLists) settled(before, after any) any {
	ao, bo := asJSObj(after), asJSObj(before)
	if ao == nil {
		return after
	}
	out := emptyJSObj()
	for _, name := range ao.ordered() {
		l, keyed := k[name]
		items, isList := ao.vals[name].([]any)
		if !keyed || !isList {
			out.set(name, ao.vals[name])
			continue
		}
		next := slices.Clone(items)
		for i, item := range items {
			code := l.code(item)
			if !slices.Contains(l.list.Codes, code) || !emptyValue(jsGet(item, l.field)) {
				continue
			}
			var value any
			if from, ok := l.list.Baselines[code]; ok && bo != nil {
				if value = bo.vals[from]; value == nil {
					stored, _ := bo.vals[name].([]any)
					value = jsGet(l.find(stored, from), l.field)
				}
			}
			next[i] = jsObjOf(l.list.Key, code, l.field, value)
		}
		out.set(name, next)
	}
	return out
}

// changesetCapRow is the row that the money limits count for one change.
func changesetCapRow(op *changesetOperation, before *jsObj, after any) packs.ChangeRow {
	keyed := changesetKeyedLists(op)
	b, a := keyed.companions(before, keyed.baseline(before, after), keyed.settled(before, after))
	return packs.ChangeRow{BeforeImage: b, AfterImage: a}
}

// companions counts a change to an item that the system sets with a money
// item, while the record holds a value for that money item and the change
// leaves it out, as a move of that money item from its baseline to the
// stored value.
func (k keyedLists) companions(stored *jsObj, before, after any) (any, any) {
	bo, ao := asJSObj(before), asJSObj(after)
	if stored == nil || bo == nil || ao == nil {
		return before, after
	}
	nextBefore, nextAfter := cloneJSObj(bo), cloneJSObj(ao)
	for _, name := range ao.ordered() {
		l, keyed := k[name]
		items, isList := ao.vals[name].([]any)
		if !keyed || !isList || len(l.list.With) == 0 {
			continue
		}
		held, _ := stored.vals[name].([]any)
		priorItems, _ := nextBefore.vals[name].([]any)
		changed := false
		for _, parent := range slices.Sorted(maps.Keys(l.list.With)) {
			value := jsGet(l.find(held, parent), l.field)
			if l.find(items, parent) != nil || emptyValue(value) || !slices.ContainsFunc(l.list.With[parent], func(c string) bool { return l.find(items, c) != nil }) {
				continue
			}
			var from any
			if field, ok := l.list.Baselines[parent]; ok {
				if from = stored.vals[field]; from == nil {
					from = jsGet(l.find(held, field), l.field)
				}
			}
			priorItems = append(slices.DeleteFunc(slices.Clone(priorItems), func(v any) bool { return l.code(v) == parent }), jsObjOf(l.list.Key, parent, l.field, from))
			items = append(slices.Clone(items), jsObjOf(l.list.Key, parent, l.field, value))
			changed = true
		}
		if changed {
			nextBefore.set(name, priorItems)
			nextAfter.set(name, items)
		}
	}
	return nextBefore, nextAfter
}

func emptyBody(v any) bool {
	if list, ok := v.([]any); ok {
		return len(list) == 0
	}
	o := asJSObj(v)
	return v == nil || o != nil && len(o.vals) == 0
}

// changesetCompareKinds is the way each field with a unit compares: as a
// number for money, percent, or count, and as a date for a date.
func changesetCompareKinds(op *changesetOperation) map[string]string {
	out := map[string]string{}
	for field, u := range op.Units {
		switch {
		case u.Unit == "date":
			out[field] = "date"
		case slices.Contains([]string{"money", "percent", "count"}, u.Unit) || u.UnitBy != nil:
			out[field] = "number"
		}
	}
	return out
}

// sameValue reports whether a value that the store reads back holds the
// expected value. A number compares as an exact decimal, so 7000 matches the
// 7000.000000 that a store reads back. A date compares by calendar day when
// the expected value has no time, and else by instant. Another field
// compares as text.
func sameValue(actual, expected any, kind string) bool {
	scalar := func(v any) bool {
		switch v.(type) {
		case string, float64, bool:
			return true
		}
		return false
	}
	if !scalar(actual) || !scalar(expected) {
		return false
	}
	a, b := strings.TrimSpace(jsTemplate(actual)), strings.TrimSpace(jsTemplate(expected))
	switch kind {
	case "date":
		return sameDate(a, b)
	case "number":
		if !plainDecimal.MatchString(a) || !plainDecimal.MatchString(b) {
			return false
		}
		x, okX := new(big.Rat).SetString(a)
		y, okY := new(big.Rat).SetString(b)
		return okX && okY && x.Cmp(y) == 0
	}
	return a == b
}

var dateLayouts = []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02 15:04:05Z07:00", "2006-01-02 15:04:05", "2006-01-02T15:04", "2006-01-02 15:04"}

// parseDate reads a date with an optional time. hasTime is false for a
// plain date.
func parseDate(text string) (t time.Time, hasTime, ok bool) {
	if d, err := time.Parse(time.DateOnly, text); err == nil {
		return d, false, true
	}
	for _, layout := range dateLayouts {
		if d, err := time.Parse(layout, text); err == nil {
			return d, true, true
		}
	}
	return time.Time{}, false, false
}

func sameDate(actual, expected string) bool {
	want, wantTime, okWant := parseDate(expected)
	got, _, okGot := parseDate(actual)
	if !okWant || !okGot {
		return actual == expected
	}
	if !wantTime {
		return got.Format(time.DateOnly) == want.Format(time.DateOnly)
	}
	return got.Equal(want)
}

// valueContains is jsDeepContains that compares each scalar with sameValue.
func valueContains(actual, expected any, key string, kind func(string) string) bool {
	if list, ok := expected.([]any); ok {
		got, isList := actual.([]any)
		if !isList {
			return false
		}
		for i, v := range list {
			var item any = jsUndefined{}
			if i < len(got) {
				item = got[i]
			}
			if !valueContains(item, v, key, kind) {
				return false
			}
		}
		return true
	}
	if obj := asJSObj(expected); obj != nil {
		if !jsIsRecord(actual) {
			return false
		}
		for _, k := range obj.ordered() {
			if !valueContains(jsLookup(actual, k), obj.vals[k], k, kind) {
				return false
			}
		}
		return true
	}
	return jsDeepContains(actual, expected) || sameValue(actual, expected, kind(key))
}

// contains is valueContains that pairs the items of a keyed list by their
// key, and reads a cleared item as one that the record no longer holds. An
// item that the store holds and the change does not name never fails it.
func (k keyedLists) contains(actual, expected any, kinds map[string]string) bool {
	top := func(key string) string { return kinds[key] }
	obj := asJSObj(expected)
	if obj == nil || len(k) == 0 {
		return valueContains(actual, expected, "", top)
	}
	if !jsIsRecord(actual) {
		return false
	}
	for _, name := range obj.ordered() {
		want, got := obj.vals[name], jsLookup(actual, name)
		l, keyed := k[name]
		items, isList := want.([]any)
		if !keyed || !isList {
			if !valueContains(got, want, name, top) {
				return false
			}
			continue
		}
		have, _ := got.([]any)
		for _, item := range items {
			code := l.code(item)
			match := l.find(have, code)
			if l.cleared(jsGet(item, l.field)) {
				if match != nil && !emptyValue(jsGet(match, l.field)) {
					return false
				}
				continue
			}
			if match == nil || !valueContains(match, item, "", l.kind(code, kinds)) {
				return false
			}
		}
	}
	return true
}

// changesetSystem names the system of a pack in its own words, such as "the
// store", or by the pack name.
func changesetSystem(def *changesetDefinition, rt *changesetRuntime) string {
	if label := strings.TrimSpace(def.Adapter.SystemLabel); label != "" {
		return label
	}
	return rt.packName
}

// changesetUnconfirmed says in plain words why the read after a write does
// not confirm it: an item that the change removes and that the record still
// holds, or else the record that does not show the requested values.
func changesetUnconfirmed(op *changesetOperation, system, ref string, units, reconciled *jsObj, expected any) string {
	record := op.RecordLabel
	if record == "" {
		record = "record"
	}
	if ref == "" {
		ref = "the " + record
	}
	lead := strings.ToUpper(system[:1]) + system[1:]
	keyed := changesetKeyedLists(op)
	if exp := asJSObj(expected); exp != nil {
		for _, name := range exp.ordered() {
			l, ok := keyed[name]
			items, isList := exp.vals[name].([]any)
			if !ok || !isList {
				continue
			}
			have, _ := jsGet(reconciled, name).([]any)
			for _, item := range items {
				code := l.code(item)
				held := jsGet(l.find(have, code), l.field)
				if !l.cleared(jsGet(item, l.field)) || emptyValue(held) {
					continue
				}
				value := changeValue(held)
				if slices.Contains(l.list.Codes, code) {
					value = changeFormat{units: units}.value(l.field, held)
				}
				label := l.label(code)
				article := "a"
				if strings.ContainsAny(label[:1], "aeiouAEIOU") {
					article = "an"
				}
				return fmt.Sprintf("%s still holds %s %s of %s for %s. Check the %s in %s.", lead, article, label, value, ref, record, system)
			}
		}
	}
	return fmt.Sprintf("%s does not show the requested values for %s. Check the %s in %s.", lead, ref, record, system)
}

var changesetFieldName = regexp.MustCompile(`^[_A-Za-z][_0-9A-Za-z]*$`)

// changesetMutationField is the expose_as alias DeepORG gives the namespaced
// mutation root of an operation of the API source.
func changesetMutationField(prefix, root string) (string, error) {
	field, ok := strings.CutPrefix(root, prefix)
	if prefix == "" || !ok || !changesetFieldName.MatchString(field) {
		return "", errors.New("invalid mutation root")
	}
	return field, nil
}

func (as *changesetAsync) terminal(status float64) bool { return slices.Contains(as.Terminal, status) }

func (as *changesetAsync) id(value any) string {
	if obj := asJSObj(value); obj != nil {
		for _, k := range as.IDFields {
			if s, ok := obj.vals[k].(string); ok && s != "" {
				return s
			}
		}
	}
	if s, ok := value.(string); ok && utf16Len(s) >= 8 {
		return strings.TrimSuffix(strings.TrimPrefix(s, `"`), `"`)
	}
	return ""
}

func (as *changesetAsync) operations(value any) []*jsObj {
	obj := asJSObj(value)
	if obj == nil {
		return nil
	}
	var list []any
	for _, k := range as.ListFields {
		if l, ok := obj.vals[k].([]any); ok {
			list = l
			break
		}
	}
	var out []*jsObj
	for _, item := range list {
		if o := asJSObj(item); o != nil {
			out = append(out, o)
		}
	}
	return out
}

func (as *changesetAsync) status(op *jsObj) float64 {
	for _, k := range as.StatusFields {
		v := jsLookup(op, k)
		if _, undef := v.(jsUndefined); !undef && v != nil {
			return jsScalarNumber(v)
		}
	}
	return -1
}

type changesetMutationResult struct {
	requestID string
	response  any
}

func changesetActionUser(req *actionRequestRecord, packID string) string {
	if req.ApprovedBy != nil {
		return *req.ApprovedBy
	}
	if req.ActorUserID != nil {
		return *req.ActorUserID
	}
	return packID + "-executor"
}

// executeChangesetMutation sets *sent just before it sends the write. An
// error with *sent false means that nothing reached the source.
func (a *API) executeChangesetMutation(ctx context.Context, req *actionRequestRecord, rt *changesetRuntime, op *changesetOperation, path *jsObj, body any, role string, sent *bool) (*changesetMutationResult, error) {
	if op.Identity != nil {
		if err := assertChangesetIdentity(rt, op.Identity, path, body); err != nil {
			return nil, err
		}
	}
	field, err := changesetMutationField(rt.rootPrefix, op.MutationRoot)
	if err != nil {
		return nil, fmt.Errorf("OpenNeko did not send this change because the %s pack names its write operation incorrectly. Ask an admin to update the pack.", rt.packName)
	}
	callPath := path
	if op.OmitPath {
		callPath = emptyJSObj()
	}
	normalized, err := changesetNormalizePath(rt, op, callPath)
	if err != nil {
		return nil, err
	}
	call := jsObjOf("path", normalized)
	if body != nil {
		if o := asJSObj(body); o == nil || len(o.vals) > 0 {
			call.set("body", body)
		}
	}
	token, err := a.mintGraphjinToken(graphjinClaims{orgID: req.OrgID, userID: changesetActionUser(req, rt.packID), role: role}, 60*time.Second)
	if err != nil {
		return nil, err
	}
	query := fmt.Sprintf("mutation ExecuteChange($call: JSON!) { %s(call: $call) { ok status_code operation_id request_id response_json } }", field)
	if sent != nil {
		*sent = true
	}
	data, messages, err := a.packActionGraphjinQuery(ctx, rt.graphjinEndpoint, role, token, nil, query, jsObjOf("call", call))
	if err != nil {
		return nil, err
	}
	resp := asJSObj(jsLookup(data, field))
	if len(messages) > 0 || resp == nil {
		if len(messages) > 0 {
			return nil, errors.New(strings.Join(messages, "; "))
		}
		return nil, fmt.Errorf("%s returned no result for the change", rt.packName)
	}
	statusLabel := "unknown"
	status := 500.0
	if v := resp.vals["status_code"]; v != nil {
		statusLabel = jsTemplate(v)
		status = jsScalarNumber(v)
	}
	if resp.vals["ok"] != true || status >= 400 {
		log.Printf("[packs] %s change %s: HTTP %s", rt.packID, op.OperationID, statusLabel)
		return nil, fmt.Errorf("%s refused the change. Check the record in %s, then retry.", rt.packName, rt.packName)
	}
	requestID, _ := resp.vals["request_id"].(string)
	return &changesetMutationResult{requestID: requestID, response: parseResponseJSON(resp.vals["response_json"])}, nil
}

func waitForChangesetAsync(ctx context.Context, rt *changesetRuntime, as *changesetAsync, id string, pause time.Duration) (any, error) {
	limit := time.Duration(positiveOr(as.TimeoutSeconds, 90) * float64(time.Second))
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) {
		target := rt.baseURL + rt.readPrefix + strings.ReplaceAll(as.StatusPath, "{id}", encodeURIComponent(id))
		status, last, err := changesetGet(ctx, rt, target, 10*time.Second)
		if err != nil {
			return nil, err
		}
		if status < 200 || status > 299 {
			log.Printf("[packs] %s status read %s: HTTP %d", rt.packID, target, status)
			return nil, fmt.Errorf("%s did not report the result of the change. Check the record in %s before you retry.", rt.packName, rt.packName)
		}
		if ops := as.operations(last); len(ops) > 0 {
			done := true
			for _, op := range ops {
				if !as.terminal(as.status(op)) {
					done = false
				}
			}
			if done {
				return last, nil
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(pause):
		}
	}
	return nil, fmt.Errorf("%s did not finish the change within %s seconds", rt.packName, jsNumberText(limit.Seconds()))
}

func (a *API) changesetReceipt(ctx context.Context, rt *changesetRuntime, orgID string) any {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if _, err := readPackQuery(rt.receipt.Query); err != nil {
		return []any{}
	}
	token, err := a.mintGraphjinToken(graphjinClaims{orgID: orgID, userID: rt.packID + "-reconciliation", role: "member"}, 60*time.Second)
	if err != nil {
		return []any{}
	}
	data, _, err := a.packActionGraphjinQuery(ctx, rt.graphjinEndpoint, "", token, nil, rt.receipt.Query, emptyJSObj())
	if err != nil {
		return []any{}
	}
	if list, ok := jsLookup(data, rt.receipt.Field).([]any); ok {
		return list
	}
	return []any{}
}

func (a *API) packDomainControl(ctx context.Context, orgID, packID, packName, domain string) (*packDomainControl, error) {
	var enabled, autoExecute bool
	var rawCaps []byte
	err := a.DB.QueryRow(ctx, `select enabled, auto_execute, caps from pack_domain_control where org_id = $1 and pack_id = $3 and domain = $2 limit 1`,
		orgID, domain, packID).Scan(&enabled, &autoExecute, &rawCaps)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if err != nil || !enabled {
		return nil, fmt.Errorf("%s %s changes are disabled by the administrator", packName, domain)
	}
	control := &packDomainControl{caps: map[string]float64{}, autoExecute: autoExecute}
	var caps map[string]any
	_ = json.Unmarshal(rawCaps, &caps)
	for k, v := range caps {
		if f, ok := v.(float64); ok {
			control.caps[k] = f
		}
	}
	return control, nil
}

// errorDetails starts the technical part of an error. The web app shows the
// text before it to people and keeps the rest under Details.
const errorDetails = "\n\nDetails: "

func detailedError(text, detail string) error { return errors.New(text + errorDetails + detail) }

// changesetServerKeys are the payload keys that only core writes.
var changesetServerKeys = []string{"preview", "inverse_of"}

func withoutServerKeys(payload any) any {
	switch p := payload.(type) {
	case *jsObj:
		if p != nil {
			return dropKeysOf(p, changesetServerKeys...)
		}
	case map[string]any:
		out := maps.Clone(p)
		for _, k := range changesetServerKeys {
			delete(out, k)
		}
		return out
	}
	return payload
}

func parseChangesetPayload(packName string, p *jsObj) (*changesetChangePayload, error) {
	operation, _ := p.vals["operation"].(string)
	operation = strings.TrimSpace(operation)
	key, _ := p.vals["idempotency_key"].(string)
	key = strings.TrimSpace(key)
	if operation == "" {
		return nil, fmt.Errorf("%s change needs an operation", packName)
	}
	scope := asJSObj(p.vals["scope"])
	if scope == nil || len(scope.vals) == 0 {
		return nil, fmt.Errorf("%s change needs a named scope", packName)
	}
	rawRows, ok := p.vals["rows"].([]any)
	if !ok || len(rawRows) == 0 {
		return nil, fmt.Errorf("%s change needs at least one row", packName)
	}
	if n := utf16Len(key); n < 8 || n > 200 {
		return nil, detailedError(fmt.Sprintf("Each %s change needs its own change key of 8 to 200 characters.", packName),
			"idempotency_key must hold 8 to 200 characters")
	}
	out := &changesetChangePayload{operation: operation, scope: scope, idempotencyKey: key}
	for i, raw := range rawRows {
		item := asJSObj(raw)
		if item == nil {
			return nil, fmt.Errorf("%s row %d must be an object", packName, i+1)
		}
		ref, _ := item.vals["entity_ref"].(string)
		ref = strings.TrimSpace(ref)
		if ref == "" {
			return nil, detailedError(fmt.Sprintf("Row %d of the %s change does not name its record.", i+1, packName),
				fmt.Sprintf("rows[%d].entity_ref is empty", i))
		}
		if utf8.RuneCountInString(ref) > factValueMax {
			return nil, fmt.Errorf("Row %d of the %s change names its record with more than %d characters. Use the record's own number or code.", i+1, packName, factValueMax)
		}
		row := changesetChangeRow{entityRef: ref, path: emptyJSObj(), query: emptyJSObj(), body: emptyJSObj()}
		if v, ok := item.vals["path"]; ok {
			if row.path = asJSObj(v); row.path == nil {
				return nil, fmt.Errorf("%s row %d path must be an object", packName, i+1)
			}
		}
		if v, ok := item.vals["query"]; ok {
			if row.query = asJSObj(v); row.query == nil {
				return nil, fmt.Errorf("%s row %d query must be an object", packName, i+1)
			}
		}
		if v, ok := item.vals["body"]; ok {
			_, isList := v.([]any)
			if !jsIsRecord(v) && !isList {
				return nil, fmt.Errorf("%s row %d body must be an object or array", packName, i+1)
			}
			row.body = v
		}
		out.rows = append(out.rows, row)
	}
	out.autoRuleID, _ = p.vals["auto_rule_id"].(string)
	return out, nil
}

type packAutoCheck struct {
	autoExecution    bool
	actionsToday     int
	cooldownBreaches []string
}

func (a *API) assertPackAutoRule(ctx context.Context, req *actionRequestRecord, rt *changesetRuntime, payload *changesetChangePayload, domain string) (*packAutoCheck, error) {
	if payload.autoRuleID == "" {
		return &packAutoCheck{}, nil
	}
	var ruleID, ruleDomain, actionKind string
	var enabled bool
	var dailyCap, cooldown int
	err := a.DB.QueryRow(ctx, `
		select id::text, enabled, domain, action_kind, daily_cap, cooldown_seconds
		  from pack_auto_rule where id::text = $1 and org_id = $2 and pack_id = $3 limit 1`,
		payload.autoRuleID, req.OrgID, rt.packID).Scan(&ruleID, &enabled, &ruleDomain, &actionKind, &dailyCap, &cooldown)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if err != nil || !enabled || ruleDomain != domain || actionKind != req.Kind {
		return nil, fmt.Errorf("%s automatic rule is unavailable for this change", rt.packName)
	}
	var domainCount, ruleCount int
	if err := a.DB.QueryRow(ctx, `
		select count(*)::int,
		       (count(*) filter (where cap_snapshot->>'autoRuleId' = $2))::int
		  from action_changeset
		 where org_id = $1 and pack_id = $3
		   and (cap_snapshot->>'autoExecution')::boolean is true
		   and created_at >= date_trunc('day', now())`, req.OrgID, ruleID, rt.packID).Scan(&domainCount, &ruleCount); err != nil {
		return nil, err
	}
	check := &packAutoCheck{autoExecution: true, actionsToday: domainCount, cooldownBreaches: []string{}}
	if cooldown > 0 && len(payload.rows) > 0 {
		refs := make([]string, len(payload.rows))
		for i, r := range payload.rows {
			refs[i] = r.entityRef
		}
		rows, err := a.DB.Query(ctx, `
			select distinct r.entity_ref
			  from action_changeset_row r
			  join action_changeset c on c.id = r.changeset_id
			 where c.org_id = $1 and c.pack_id = $4 and r.entity_ref = any($2::text[]) and r.status = 'applied'
			   and r.finished_at >= now() - ($3 * interval '1 second')`, req.OrgID, refs, cooldown, rt.packID)
		if err != nil {
			return nil, err
		}
		breaches, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return nil, err
		}
		check.cooldownBreaches = append(check.cooldownBreaches, breaches...)
	}
	if ruleCount >= dailyCap {
		if _, err := a.DB.Exec(ctx, `update pack_auto_rule set enabled = false, suspended_reason = 'daily_cap_exhausted', updated_at = now() where id::text = $1`, ruleID); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("%s automatic rule daily cap of %d is exhausted", rt.packName, dailyCap)
	}
	return check, nil
}

func (a *API) packClassifications(ctx context.Context, orgID, packID, domain, entityType string, controls *packs.Controls) ([]packs.AttributeClassification, error) {
	rows, err := a.DB.Query(ctx, `
		select domain, entity_type, attribute, risk_class, category, rationale
		  from pack_attribute_classification
		 where org_id = $1 and pack_id = $4 and domain = $2 and entity_type = $3`, orgID, domain, entityType, packID)
	if err != nil {
		return nil, err
	}
	stored, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (packs.AttributeClassification, error) {
		var c packs.AttributeClassification
		err := row.Scan(&c.Domain, &c.EntityType, &c.Attribute, &c.RiskClass, &c.Category, &c.Rationale)
		return c, err
	})
	if err != nil {
		return nil, err
	}
	if len(stored) == 0 {
		return controls.Classifications, nil
	}
	return stored, nil
}

func (a *API) requireHumanApproval(ctx context.Context, req *actionRequestRecord, packName string) error {
	human, err := a.hasHumanActionApproval(ctx, req)
	if err != nil {
		return err
	}
	if !human {
		return fmt.Errorf("This %s change requires approval from a human administrator", packName)
	}
	return nil
}

type preparedRow struct {
	input          changesetChangeRow
	before         *jsObj
	classification packs.ChangeClassification
}

// changesetUnchanged reports whether the record already holds every value
// of a row of an update, by the rules of the check after a write.
func changesetUnchanged(op *changesetOperation, row preparedRow) bool {
	if op.Effect == "create" || op.Effect == "delete" || op.ReadPath == "" || len(op.Expect) > 0 || len(row.before.vals) == 0 {
		return false
	}
	return changesetConfirmed(op, row.before, changesetExpectedAfterImage(op, row.input.body))
}

// changesetNothingToChange says in plain words that the records already
// hold the requested values.
func changesetNothingToChange(op *changesetOperation, rows []preparedRow, units *jsObj) string {
	const nothing = " Nothing needs to change."
	if len(rows) > 1 {
		entity := plainWords(op.EntityType)
		if entity == "" {
			entity = "record"
		}
		return fmt.Sprintf("All %d %ss already hold the requested values.", len(rows), entity) + nothing
	}
	ref := factValue(rows[0].input.entityRef)
	after := changesetExpectedAfterImage(op, rows[0].input.body)
	before := changesetProjectBeforeImage(rows[0].before, after)
	if diffs := keyedDiffs(changeDiffs(before, after, exactSame), units, exactSame); len(diffs) == 1 {
		d := diffs[0]
		if emptyValue(d.after) {
			return ref + " already has " + d.absent() + "." + nothing
		}
		if value := (changeFormat{units, before, after}).value(d.key, d.before); value != "" {
			return fmt.Sprintf("%s already has %s of %s.", ref, withArticle(d.attr), value) + nothing
		}
	}
	return ref + " already holds the requested values." + nothing
}

// changesetPreview is the preview of a change that the approval card and a
// refusal read.
func changesetPreview(def *changesetDefinition, op *changesetOperation, prepared []preparedRow, caps packs.CapEvaluation, mode string, inputs map[string]any) *jsObj {
	previewRows := make([]any, len(prepared))
	for i, row := range prepared {
		after := changesetExpectedAfterImage(op, row.input.body)
		before := changesetProjectBeforeImage(row.before, after)
		if def.Adapter.MinimizePreview {
			attrs := make([]any, len(row.classification.Attributes))
			for j, attr := range row.classification.Attributes {
				attrs[j] = attr.Attribute
			}
			previewRows[i] = jsObjOf(
				"entity_ref", row.input.entityRef,
				"attributes", attrs,
				"before_hash", jsHash(before),
				"after_hash", jsHash(after),
				"data_minimized", true,
			)
			continue
		}
		requirements := make([]any, len(row.classification.Attributes))
		for j, attr := range row.classification.Attributes {
			requirements[j] = jsObjOf(
				"attribute", attr.Attribute,
				"category", attr.Category,
				"reviewed", attr.Reviewed,
				"execution_mode", string(packs.ExecutionModeFor(attr.RiskClass)),
			)
		}
		previewRows[i] = jsObjOf(
			"entity_ref", row.input.entityRef,
			"before", before,
			"after", after,
			"approval_requirements", requirements,
		)
	}
	var previewExposure any
	if caps.ProjectedExposure != nil {
		previewExposure = *caps.ProjectedExposure
	}
	preview := jsObjOf(
		"execution_mode", mode,
		"entity_type", op.EntityType,
		"effect", op.Effect,
		"record_label", changesetPartLabel(op),
		"row_count", float64(len(prepared)),
		"projected_exposure", previewExposure,
		"escalations", jsValueOf(caps.Escalations),
		"caps", jsValueOf(caps.Snapshot),
		"rows", previewRows,
	)
	if units := changesetUnits(op, inputs); units != nil && !def.Adapter.MinimizePreview {
		preview.set("units", units)
	}
	return preview
}

// prepareChangeset reads the before-images, classifies and caps the change,
// and stores the change-set preview.
func (a *API) prepareChangeset(ctx context.Context, req *actionRequestRecord, pack *installedPack, def *changesetDefinition) error {
	payload, err := parseChangesetPayload(pack.name, req.Payload)
	if err != nil {
		return err
	}
	op, ok := def.Adapter.Operations[payload.operation]
	if !ok {
		return fmt.Errorf("%s has no operation %s here. Use one of these operations: %s.", pack.name, payload.operation,
			strings.Join(slices.Sorted(maps.Keys(def.Adapter.Operations)), ", "))
	}
	packID := pack.id
	control, err := a.packDomainControl(ctx, req.OrgID, packID, pack.name, def.Domain)
	if err != nil {
		return err
	}
	rt, err := a.loadChangesetRuntime(ctx, req.OrgID, pack, def)
	if err != nil {
		return err
	}
	if rt.controls == nil || len(rt.controls.CapRules) == 0 {
		return fmt.Errorf("The %s pack declares no change limits, so OpenNeko cannot check this change. Update the pack, then retry.", rt.packName)
	}
	classifications, err := a.packClassifications(ctx, req.OrgID, packID, def.Domain, op.EntityType, rt.controls)
	if err != nil {
		return err
	}
	prepared := make([]preparedRow, 0, len(payload.rows))
	for _, row := range payload.rows {
		if err := changesetBodyShape(&op, rt.packName, row.body); err != nil {
			return err
		}
		if len(op.BodyFields) > 0 && emptyBody(changesetExpectedAfterImage(&op, row.body)) {
			return fmt.Errorf("Each row of %s needs a body with the values to send. The body may hold: %s.", payload.operation, strings.Join(op.BodyFields, ", "))
		}
	}
	for i, row := range payload.rows {
		before := emptyJSObj()
		if op.Effect != "create" {
			read, err := readChangesetEntity(ctx, rt, &op, row.path, row.query, row.body)
			if err != nil {
				return err
			}
			if read != nil {
				before = read
			}
		}
		row.body = changesetKeyedLists(&op).clearWith(&op, row.body, before)
		payload.rows[i].body = row.body
		classification := packs.ClassifyChange(packs.ClassifyInput{
			Domain:          def.Domain,
			EntityType:      op.EntityType,
			OperationID:     op.OperationID,
			DefaultClass:    op.DefaultClass,
			Body:            row.body,
			Classifications: classifications,
			Controls:        rt.controls,
		})
		if classification.RiskClass == 0 {
			return fmt.Errorf("%s %s cannot be performed by OpenNeko; complete it in %s", rt.packName, op.OperationID, rt.controls.CompleteIn)
		}
		row.entityRef = changesetRowRef(&op, row, before)
		payload.rows[i].entityRef = row.entityRef
		prepared = append(prepared, preparedRow{input: row, before: before, classification: classification})
	}
	changes := slices.DeleteFunc(slices.Clone(prepared), func(row preparedRow) bool { return changesetUnchanged(&op, row) })
	if len(changes) == 0 {
		return errors.New(changesetNothingToChange(&op, prepared, changesetUnits(&op, pack.inputs)))
	}
	prepared = changes
	classifiedRisk := op.DefaultClass
	for _, row := range prepared {
		classifiedRisk = min(classifiedRisk, row.classification.RiskClass)
	}
	auto, err := a.assertPackAutoRule(ctx, req, rt, payload, def.Domain)
	if err != nil {
		return err
	}
	capRows := make([]packs.ChangeRow, len(prepared))
	for i, row := range prepared {
		capRows[i] = changesetCapRow(&op, row.before, changesetExpectedAfterImage(&op, row.input.body))
	}
	moved, err := changesetExposure(&op, capRows)
	if err != nil {
		return err
	}
	currency, err := changesetCurrency(&op, pack.inputs, capRows, rt.packName)
	if err != nil {
		return err
	}
	day := exposureDay{orgID: req.OrgID, packID: packID, domain: def.Domain, requestID: req.ID, key: payload.idempotencyKey, currency: currency}
	exposureToday, sameCurrency, err := day.sum(ctx, a.DB)
	if err != nil {
		return err
	}
	caps := packs.EvaluateCaps(rt.controls, packs.CapsInput{
		PercentFields: func(row packs.ChangeRow) []string {
			return changesetPercentFields(&op, row.BeforeImage, row.AfterImage)
		},
		Domain:            def.Domain,
		OperationID:       op.OperationID,
		RiskClass:         classifiedRisk,
		Rows:              capRows,
		Caps:              control.caps,
		ProjectedExposure: &moved,
		ExposureToday:     &exposureToday,
		AutoExecution:     auto.autoExecution,
		AutoActionsToday:  auto.actionsToday,
		CooldownBreaches:  auto.cooldownBreaches,
		Money:             day.money(sameCurrency),
	})
	mode := string(packs.ExecutionModeFor(caps.RiskClass))
	preview := changesetPreview(def, &op, prepared, caps, mode, pack.inputs)
	refuse := func(err error) error {
		next := cloneJSObj(req.Payload)
		next.set("preview", preview)
		if stored := a.setActionRequestPayload(ctx, req, next); stored != nil {
			return stored
		}
		return err
	}
	if !caps.Allowed {
		log.Printf("[packs] %s %s refused by the change limits: moved %v, %s", rt.packID, op.OperationID, moved, strings.Join(caps.Violations, "; "))
		return refuse(limitRefusal(strings.Join(caps.Violations, " ")))
	}
	if req.Status == "approved" && caps.RiskClass == 1 {
		if err := a.requireHumanApproval(ctx, req, rt.packName); err != nil {
			return err
		}
	}

	var existingID, existingRequest, existingOperation string
	err = a.DB.QueryRow(ctx, `
		select id::text, coalesce(action_request_id::text, ''), operation_id
		  from action_changeset where org_id = $1 and idempotency_key = $2 limit 1`,
		req.OrgID, payload.idempotencyKey).Scan(&existingID, &existingRequest, &existingOperation)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if err == nil {
		if existingRequest != req.ID || existingOperation != payload.operation {
			return fmt.Errorf("Another %s change already uses this change key. Use a new key.", rt.packName)
		}
		next := cloneJSObj(req.Payload)
		next.set("changeset_id", existingID)
		return a.setActionRequestPayload(ctx, req, next)
	}

	snapshot := asJSObj(jsValueOf(caps.Snapshot))
	if snapshot == nil {
		snapshot = emptyJSObj()
	}
	snapshot.set("autoRuleId", nil)
	if payload.autoRuleID != "" {
		snapshot.set("autoRuleId", payload.autoRuleID)
	}
	var exposure any
	if caps.ProjectedExposure != nil {
		exposure = strconv.FormatFloat(*caps.ProjectedExposure, 'f', -1, 64)
	}
	status := "pending_approval"
	if req.Status == "approved" {
		status = "approved"
	}
	summary := rt.packName + " " + payload.operation
	if req.Summary != nil {
		summary = *req.Summary
	}
	dayLimit, hasDayLimit := packs.DailyExposureLimit(rt.controls, control.caps, def.Domain, op.OperationID)
	var changesetID string
	err = pgx.BeginFunc(ctx, a.DB, func(tx pgx.Tx) error {
		if hasDayLimit && caps.ProjectedExposure != nil {
			if err := day.reserve(ctx, tx, *caps.ProjectedExposure, dayLimit, rt.packName); err != nil {
				return err
			}
		}
		if err := tx.QueryRow(ctx, `
			insert into action_changeset (
				org_id, action_request_id, domain, scope, operation_id, risk_class, status,
				summary, idempotency_key, cap_snapshot, projected_exposure, previewed_at, pack_id, projected_currency
			) values ($1, $2::uuid, $3, $4::jsonb, $5, $6, $7, $8, $9, $10::jsonb, $11::numeric, now(), $12, nullif($13, ''))
			returning id::text`,
			req.OrgID, req.ID, def.Domain, jsStringify(payload.scope, false), payload.operation, int(caps.RiskClass), status,
			summary, payload.idempotencyKey, jsStringify(snapshot, false), exposure, rt.packID, currency).Scan(&changesetID); err != nil {
			return err
		}
		for i, row := range prepared {
			after := asJSObj(row.input.body)
			if after == nil {
				after = jsObjOf("items", row.input.body)
			}
			if _, err := tx.Exec(ctx, `
				insert into action_changeset_row (
					changeset_id, row_index, entity_ref, operation_id, path, query,
					before_image, expected_current, after_image, status
				) values ($1::uuid, $2, $3, $4, $5::jsonb, $6::jsonb, $7::jsonb, $7::jsonb, $8::jsonb, 'draft')`,
				changesetID, i, row.input.entityRef, payload.operation, jsStringify(row.input.path, false),
				jsStringify(row.input.query, false), jsStringify(row.before, false), jsStringify(after, false)); err != nil {
				return err
			}
		}
		return nil
	})
	if errors.As(err, new(limitRefusal)) {
		return refuse(err)
	}
	if err != nil {
		return err
	}
	a.recordAudit(ctx, auditEvent{
		OrgID:      req.OrgID,
		EntityKind: "action_changeset",
		EntityID:   changesetID,
		Event:      "previewed",
		Payload: map[string]any{
			"actionRequestId": req.ID,
			"domain":          def.Domain,
			"operation":       payload.operation,
			"executionMode":   mode,
			"rows":            len(prepared),
			"violations":      jsValueOf(caps.Violations),
			"escalations":     jsValueOf(caps.Escalations),
		},
	})
	next := cloneJSObj(req.Payload)
	next.set("changeset_id", changesetID)
	next.set("preview", preview)
	if err := a.setActionRequestPayload(ctx, req, next); err != nil {
		return err
	}
	if auto.autoExecution && caps.RiskClass == 2 {
		if !control.autoExecute {
			return fmt.Errorf("%s %s automatic execution is disabled", rt.packName, def.Domain)
		}
		return a.autoApprovePreparedActionRequest(ctx, req,
			fmt.Sprintf("%s automatic rule %s passed its stored limits", rt.packName, payload.autoRuleID))
	}
	return nil
}

func (a *API) loadChangesetRows(ctx context.Context, changesetID string) ([]changesetStoredRow, error) {
	rows, err := a.DB.Query(ctx, `
		select id::text, entity_ref, operation_id, path, query, before_image, after_image,
		       expected_current, status, reconciled_image
		  from action_changeset_row where changeset_id = $1::uuid order by row_index`, changesetID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (changesetStoredRow, error) {
		var r changesetStoredRow
		var path, query, before, after, expected, reconciled []byte
		err := row.Scan(&r.id, &r.entityRef, &r.operationID, &path, &query, &before, &after, &expected, &r.status, &reconciled)
		r.path, r.query, r.before, r.after, r.expected = jsonbObj(path), jsonbObj(query), jsonbObj(before), jsonbObj(after), jsonbObj(expected)
		for _, p := range []**jsObj{&r.path, &r.query, &r.before, &r.after, &r.expected} {
			if *p == nil {
				*p = emptyJSObj()
			}
		}
		if reconciled != nil {
			r.reconciled = jsonbObj(reconciled)
		}
		return r, err
	})
}

// prepareChangesetUndo checks each applied row for drift and stores the
// inverse change-set as a new draft.
func (a *API) prepareChangesetUndo(ctx context.Context, req *actionRequestRecord, pack *installedPack) error {
	packID, packName := pack.id, pack.name
	originalID, _ := req.Payload.vals["changeset_id"].(string)
	entityRef, _ := req.Payload.vals["entity_ref"].(string)
	originalID, entityRef = strings.TrimSpace(originalID), strings.TrimSpace(entityRef)
	if originalID != "" && !isUUID(originalID) && entityRef == "" {
		originalID, entityRef = "", originalID
	}
	key, _ := req.Payload.vals["idempotency_key"].(string)
	if key = strings.TrimSpace(key); utf16Len(key) < 8 {
		key = "undo-" + req.ID
	}
	if originalID == "" {
		found, err := a.resolveUndoTarget(ctx, req, pack, entityRef)
		if err != nil {
			return err
		}
		originalID = found
	}
	var domain, summary, status, owner, reqKind, reqScope, reqRun string
	var risk int
	var scope []byte
	var undoWaiting bool
	err := a.DB.QueryRow(ctx, `
		select c.domain, c.summary, c.status, c.risk_class, c.scope, coalesce(c.pack_id, ''),
		       coalesce(r.kind, ''), coalesce(r.scope, ''), coalesce(r.workflow_run_id::text, ''),
		       exists (select 1 from action_changeset u where u.inverse_of_id = c.id
		                  and u.status in ('draft', 'previewed', 'pending_approval', 'approved', 'executing'))
		  from action_changeset c left join action_request r on r.id = c.action_request_id
		 where c.id::text = $1 and c.org_id = $2 limit 1`, originalID, req.OrgID).
		Scan(&domain, &summary, &status, &risk, &scope, &owner, &reqKind, &reqScope, &reqRun, &undoWaiting)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if err == nil {
		var runIDs []string
		if reqRun != "" {
			runIDs = []string{reqRun}
		}
		visible, verr := a.undoVisibility(ctx, req, runIDs)
		if verr != nil {
			return verr
		}
		if !visible(reqKind, reqScope, reqRun) {
			err = pgx.ErrNoRows
		}
	}
	if err == nil && owner != packID {
		return fmt.Errorf("This change was not made by %s, so %s cannot undo it.", packName, packName)
	}
	if err != nil || (status != "applied" && status != "partially_applied") {
		return fmt.Errorf("OpenNeko can undo only a %s change that was applied in full or in part.", packName)
	}
	if undoWaiting {
		return fmt.Errorf("An undo of this %s change already waits for a decision. Approve or reject that undo first.", packName)
	}
	rows, err := a.loadChangesetRows(ctx, originalID)
	if err != nil {
		return err
	}
	type inverseRow struct {
		original      changesetStoredRow
		operationName string
		current       *jsObj
		body          *jsObj
		inverse       *changesetOperation
	}
	var inverseRows []inverseRow
	var rt *changesetRuntime
	minimize := false
	for _, row := range rows {
		if row.status != "applied" {
			continue
		}
		def, current, err := a.changesetOperationInPack(ctx, req.OrgID, packID, packName, row.operationID)
		if err != nil {
			return err
		}
		if rt == nil {
			if rt, err = a.loadChangesetRuntime(ctx, req.OrgID, pack, def); err != nil {
				return err
			}
		}
		minimize = minimize || def.Adapter.MinimizePreview
		if !current.Reversible || current.InverseOperation == "" {
			return detailedError(fmt.Sprintf("OpenNeko cannot undo this kind of %s change.", packName),
				fmt.Sprintf("operation %s does not have a safe inverse", row.operationID))
		}
		_, inverse, err := a.changesetOperationInPack(ctx, req.OrgID, packID, packName, current.InverseOperation)
		if err != nil {
			return err
		}
		image, err := readChangesetEntity(ctx, rt, current, row.path, row.query, row.after)
		if err != nil {
			return err
		}
		if image == nil {
			image = emptyJSObj()
		}
		var expected any = row.reconciled
		if row.reconciled == nil {
			expected = changesetExpectedAfterImage(current, row.after)
		}
		if len(image.vals) > 0 && !changesetKeyedLists(current).contains(image, expected, changesetCompareKinds(current)) {
			if _, err := a.DB.Exec(ctx, `
				update action_changeset_row
				   set status = 'drifted', reconciled_image = $2::jsonb,
				       error = 'current value drifted after the original change', updated_at = now()
				 where id::text = $1`, row.id, jsStringify(image, false)); err != nil {
				return err
			}
			return detailedError(fmt.Sprintf("%s changed in %s after the earlier change, so OpenNeko did not prepare an undo.", row.entityRef, packName),
				fmt.Sprintf("entity %s drifted; inverse draft was not created", row.entityRef))
		}
		body, lost := changesetInverseBody(inverse, current, row.before, row.after, image)
		if len(lost) > 0 {
			return a.undoByHand(ctx, req, pack, originalID, row.entityRef, lost)
		}
		inverseRows = append(inverseRows, inverseRow{
			original:      row,
			operationName: current.InverseOperation,
			current:       image,
			body:          body,
			inverse:       inverse,
		})
	}
	if len(inverseRows) == 0 {
		return fmt.Errorf("This %s change has no applied rows to undo.", packName)
	}
	operationName := inverseRows[0].operationName
	for _, row := range inverseRows {
		if row.operationName != operationName {
			return detailedError(fmt.Sprintf("OpenNeko cannot undo this %s change in one step. Undo each record on its own.", packName),
				"inverse rows span multiple operations")
		}
	}
	nextStatus := "pending_approval"
	if req.Status == "approved" {
		nextStatus = "approved"
	}
	snapshot := jsObjOf("inverseOf", originalID, "driftCheckedAt", isoMillis(time.Now()))
	var createdID string
	err = pgx.BeginFunc(ctx, a.DB, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `
			insert into action_changeset (
				org_id, action_request_id, inverse_of_id, domain, scope, operation_id, risk_class,
				status, summary, idempotency_key, cap_snapshot, previewed_at, pack_id
			) values ($1, $2::uuid, $3::uuid, $4, $5::jsonb, $6, $7, $8, $9, $10, $11::jsonb, now(), $12)
			returning id::text`,
			req.OrgID, req.ID, originalID, domain, string(scope), operationName, risk,
			nextStatus, "Undo: "+summary, key, jsStringify(snapshot, false), packID).Scan(&createdID); err != nil {
			return err
		}
		for i, row := range inverseRows {
			if _, err := tx.Exec(ctx, `
				insert into action_changeset_row (
					changeset_id, row_index, entity_ref, operation_id, path, query,
					before_image, expected_current, after_image, status
				) values ($1::uuid, $2, $3, $4, $5::jsonb, $6::jsonb, $7::jsonb, $7::jsonb, $8::jsonb, 'draft')`,
				createdID, i, row.original.entityRef, operationName, jsStringify(row.original.path, false),
				jsStringify(row.original.query, false), jsStringify(row.current, false), jsStringify(row.body, false)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	a.recordAudit(ctx, auditEvent{
		OrgID:      req.OrgID,
		EntityKind: "action_changeset",
		EntityID:   createdID,
		Event:      "inverse_previewed",
		Payload:    map[string]any{"inverseOf": originalID, "rows": len(inverseRows)},
	})
	next := cloneJSObj(req.Payload)
	next.set("changeset_id", createdID)
	next.set("inverse_of", originalID)
	next.set("operation", operationName)
	previewRows := make([]any, len(inverseRows))
	for i, row := range inverseRows {
		preview := jsObjOf("entity_ref", row.original.entityRef)
		if !minimize {
			after := changesetExpectedAfterImage(row.inverse, row.body)
			preview.set("before", changesetProjectBeforeImage(row.current, after))
			preview.set("after", after)
		}
		previewRows[i] = preview
	}
	next.set("preview", jsObjOf(
		"execution_mode", string(packs.ExecutionModeFor(risk)),
		"entity_type", inverseRows[0].inverse.EntityType,
		"effect", inverseRows[0].inverse.Effect,
		"row_count", float64(len(inverseRows)),
		"rows", previewRows,
	))
	if units := changesetUnits(inverseRows[0].inverse, pack.inputs); units != nil && !minimize {
		asJSObj(next.vals["preview"]).set("units", units)
	}
	return a.setActionRequestPayload(ctx, req, next)
}

// undoByHand hands an undo to a person when the change set an item that the
// record did not hold and the operation declares no way to remove it.
func (a *API) undoByHand(ctx context.Context, req *actionRequestRecord, pack *installedPack, changesetID, entityRef string, lost []string) error {
	completeIn := pack.name
	if pack.bundle.Controls != nil && pack.bundle.Controls.CompleteIn != "" {
		completeIn = pack.bundle.Controls.CompleteIn
	}
	what := make([]string, len(lost))
	for i, label := range lost {
		what[i] = "the " + label + " of " + entityRef
	}
	remove := make([]any, len(lost))
	for i, label := range lost {
		remove[i] = label
	}
	if _, err := a.DB.Exec(ctx, `
		insert into pack_handoff (org_id, pack_id, action_request_id, kind, entity_ref, status, draft, evidence)
		values ($1, $2, $3::uuid, 'undo', $4, 'ready_for_human', $5::jsonb, $6::jsonb)`,
		req.OrgID, pack.id, req.ID, entityRef, jsStringify(jsObjOf("remove", remove), false),
		jsStringify(jsObjOf("changeset_id", changesetID), false)); err != nil {
		return err
	}
	return fmt.Errorf("OpenNeko cannot remove %s by itself, so it made no undo. A person must remove it in %s.",
		strings.Join(what, " and "), completeIn)
}

// changesetActionCreated prepares a change-set or its undo when a request
// for a pack action that uses those adapters is created.
func (a *API) changesetActionCreated(ctx context.Context, req *actionRequestRecord) error {
	def, err := a.changesetDefinitionFor(ctx, req.OrgID, req.Kind)
	if err != nil || def == nil {
		return err
	}
	role := def.role()
	if role == adapterHandoff && !def.outdated() {
		return nil
	}
	packID, err := a.actionPackID(ctx, req.OrgID, req.Kind)
	if err != nil {
		return err
	}
	pack, err := a.loadInstalledPack(ctx, req.OrgID, packID)
	if err != nil {
		return err
	}
	if def.outdated() {
		return packUpdateNeeded(pack.name)
	}
	if role == adapterChangesetUndo {
		return a.prepareChangesetUndo(ctx, req, pack)
	}
	return a.prepareChangeset(ctx, req, pack, def)
}

func (a *API) setChangesetRow(ctx context.Context, rowID, assignments string, args ...any) error {
	_, err := a.DB.Exec(ctx, `update action_changeset_row set `+assignments+`, updated_at = now() where id::text = $1`,
		append([]any{rowID}, args...)...)
	return err
}

// deriveChangesetExpected fills the declared fields of the expected image
// from the row path or from a second read.
func deriveChangesetExpected(ctx context.Context, rt *changesetRuntime, op *changesetOperation, path *jsObj, expected any) (any, error) {
	exp := asJSObj(expected)
	if exp == nil || len(op.Expect) == 0 {
		return expected, nil
	}
	next := cloneJSObj(exp)
	for _, d := range op.Expect {
		switch {
		case d.FromPath != "":
			next.set(d.Set, jsScalarNumber(jsLookupOrUndefinedNaN(path, d.FromPath)))
		case d.Read != nil:
			value := d.Otherwise
			if from := exp.vals[d.Read.From]; jsTruthy(from) {
				second := &changesetOperation{ReadPath: d.Read.Path}
				read, err := readChangesetEntity(ctx, rt, second, jsObjOf(d.Read.Param, from), emptyJSObj(), nil)
				if err != nil {
					return nil, err
				}
				value = jsScalarNumber(jsLookupOrUndefinedNaN(read, d.Read.Field)) + d.Read.Add
			}
			next.set(d.Set, value)
		}
	}
	return next, nil
}

// executeChangeset writes each approved row through DeepORG and reads the
// source back to confirm the result. A row whose write may have reached the
// source is never retried.
func (a *API) executeChangeset(ctx context.Context, req *actionRequestRecord) (*actionExecutionOutcome, error) {
	packID, err := a.actionPackID(ctx, req.OrgID, req.Kind)
	if err != nil {
		return nil, err
	}
	pack, err := a.loadInstalledPack(ctx, req.OrgID, packID)
	if err != nil {
		return nil, err
	}
	changesetID, _ := req.Payload.vals["changeset_id"].(string)
	if changesetID == "" {
		return nil, fmt.Errorf("This %s request has no prepared change. Ask for the change again.", pack.name)
	}
	var requestID, status, operationID, inverseOf string
	var risk int
	err = a.DB.QueryRow(ctx, `
		select coalesce(action_request_id::text, ''), status, operation_id, risk_class, coalesce(inverse_of_id::text, '')
		  from action_changeset where id::text = $1 and org_id = $2 limit 1`, changesetID, req.OrgID).
		Scan(&requestID, &status, &operationID, &risk, &inverseOf)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if err != nil || requestID != req.ID {
		return nil, fmt.Errorf("This %s change does not belong to the approved request. Ask for the change again.", pack.name)
	}
	if risk == 1 {
		if err := a.requireHumanApproval(ctx, req, pack.name); err != nil {
			return nil, err
		}
	}
	if status != "approved" && status != "pending_approval" {
		log.Printf("[packs] %s change %s has status %s", packID, changesetID, status)
		return nil, fmt.Errorf("This %s change is not approved, so OpenNeko did not run it.", pack.name)
	}
	def, op, err := a.changesetOperationInPack(ctx, req.OrgID, packID, pack.name, operationID)
	if err != nil {
		return nil, err
	}
	control, err := a.packDomainControl(ctx, req.OrgID, packID, pack.name, def.Domain)
	if err != nil {
		return nil, err
	}
	rt, err := a.loadChangesetRuntime(ctx, req.OrgID, pack, def)
	if err != nil {
		return nil, err
	}
	rows, err := a.loadChangesetRows(ctx, changesetID)
	if err != nil {
		return nil, err
	}
	async := op.Async
	if op.ResultMode == "async_bulk" && async == nil {
		return nil, fmt.Errorf("%s operation %s declares no async block. Update the pack, then retry.", rt.packName, operationID)
	}
	if async != nil && op.ReadPath != "" {
		drifted := false
		for _, row := range rows {
			current, err := readChangesetEntity(ctx, rt, op, row.path, row.query, row.after)
			if err != nil {
				return nil, err
			}
			var seen any = current
			if current == nil {
				seen = emptyJSObj()
			}
			if len(row.expected.vals) > 0 && !jsCanonicalEqual(seen, row.expected) {
				drifted = true
				if err := a.setChangesetRow(ctx, row.id, `status = 'drifted', reconciled_image = $2::jsonb,
					error = 'value changed after preview', finished_at = now()`, jsonbArg(current)); err != nil {
					return nil, err
				}
			}
		}
		if drifted {
			if _, err := a.DB.Exec(ctx, `update action_changeset set status = 'reconcile_required', reconciled_at = now(), updated_at = now() where id::text = $1`, changesetID); err != nil {
				return nil, err
			}
			return nil, fmt.Errorf("The record in %s changed after the preview, so OpenNeko sent nothing. Review the change again.", rt.packName)
		}
	}
	role := rt.roles[strconv.Itoa(risk)]
	if role == "" {
		log.Printf("[packs] %s has no executor role for risk class %d", rt.packID, risk)
		return nil, fmt.Errorf("The %s pack gives no one the right to run a change at this approval level. Ask an admin to update the pack.", rt.packName)
	}
	dayLimit, hasDayLimit := packs.DailyExposureLimit(rt.controls, control.caps, def.Domain, op.OperationID)
	day := exposureDay{orgID: req.OrgID, packID: packID, domain: def.Domain, changesetID: changesetID}
	if err := pgx.BeginFunc(ctx, a.DB, func(tx pgx.Tx) error {
		var moved *float64
		if err := tx.QueryRow(ctx, `select projected_exposure::float8, coalesce(projected_currency, '') from action_changeset where id::text = $1 for update`,
			changesetID).Scan(&moved, &day.currency); err != nil {
			return err
		}
		if hasDayLimit && moved != nil && inverseOf == "" {
			if err := day.reserve(ctx, tx, *moved, dayLimit, rt.packName); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `
			update action_changeset
			   set status = 'executing', approved_by_user_id = $2, approved_at = coalesce($3, now()), updated_at = now()
			 where id::text = $1`, changesetID, nullableStringPtr(req.ApprovedBy), req.ApprovedAt)
		return err
	}); err != nil {
		return nil, err
	}

	var asyncID string
	var asyncStatus any
	if async != nil {
		var items []any
		for _, row := range rows {
			body := any(row.after)
			if list, ok := row.after.vals["items"].([]any); ok && len(row.after.vals) == 1 {
				body = list
			}
			if list, ok := body.([]any); ok {
				items = append(items, list...)
			} else {
				items = append(items, body)
			}
		}
		if items == nil {
			items = []any{}
		}
		result, err := a.executeChangesetMutation(ctx, req, rt, op, emptyJSObj(), items, role, nil)
		if err != nil {
			return nil, err
		}
		if asyncID = async.id(result.response); asyncID == "" {
			return nil, fmt.Errorf("%s did not return a reference for the change", rt.packName)
		}
		if _, err := a.DB.Exec(ctx, `update action_changeset set bulk_uuid = $2, updated_at = now() where id::text = $1`, changesetID, asyncID); err != nil {
			return nil, err
		}
		if _, err := a.DB.Exec(ctx, `
			update action_changeset_row
			   set status = 'submitted', external_ref = $2, started_at = now(), updated_at = now()
			 where changeset_id = $1::uuid`, changesetID, asyncID); err != nil {
			return nil, err
		}
		if asyncStatus, err = waitForChangesetAsync(ctx, rt, async, asyncID, changesetAsyncPoll); err != nil {
			return nil, err
		}
	}

	applied, failed, reconcileRequired := 0, 0, 0
	firstRowError, unconfirmed := "", ""
	var terminal []*jsObj
	if async != nil {
		terminal = async.operations(asyncStatus)
	}
	for index, row := range rows {
		writeAttempted := async != nil
		rowErr := func() error {
			if async != nil {
				code := -1.0
				if index < len(terminal) {
					code = async.status(terminal[index])
				}
				if !slices.Contains(async.Success, code) {
					reconcileRequired++
					return a.setChangesetRow(ctx, row.id, `status = 'reconcile_required', error = $2, finished_at = now()`,
						rt.packName+" row failed with terminal status "+jsNumberText(code))
				}
			}
			var current *jsObj
			if op.Effect != "create" {
				read, err := readChangesetEntity(ctx, rt, op, row.path, row.query, row.after)
				if err != nil {
					return err
				}
				current = read
			}
			var seen any = current
			if current == nil {
				seen = emptyJSObj()
			}
			if async == nil && op.ReadPath != "" && len(row.expected.vals) > 0 && !jsCanonicalEqual(seen, row.expected) {
				if err := a.setChangesetRow(ctx, row.id, `status = 'drifted', reconciled_image = $2::jsonb,
					error = 'value changed after preview', finished_at = now()`, jsonbArg(current)); err != nil {
					return err
				}
				reconcileRequired++
				return nil
			}
			var response *changesetMutationResult
			if async == nil {
				if err := a.setChangesetRow(ctx, row.id, `status = 'submitted', started_at = now()`); err != nil {
					return err
				}
				result, err := a.executeChangesetMutation(ctx, req, rt, op, row.path, row.after, role, &writeAttempted)
				if err != nil {
					return err
				}
				response = result
			}
			path := row.path
			if response != nil {
				path = changesetReconciledPath(op, row.path, response.response)
			}
			if !jsCanonicalEqual(path, row.path) {
				if err := a.setChangesetRow(ctx, row.id, `path = $2::jsonb`, jsStringify(path, false)); err != nil {
					return err
				}
			}
			readOp := op
			if op.Reread != "" {
				var resp any
				if response != nil {
					resp = response.response
				}
				documentID := jsScalarNumber(resp)
				if !isSafeInteger(documentID) || documentID < 1 {
					return fmt.Errorf("%s response did not identify the created document", rt.packName)
				}
				copied := *op
				copied.ReadPath = strings.ReplaceAll(op.Reread, "{result}", jsNumberText(documentID))
				readOp = &copied
			}
			reconciled, err := readChangesetEntity(ctx, rt, readOp, path, row.query, row.after)
			if err != nil {
				return err
			}
			expected, err := deriveChangesetExpected(ctx, rt, op, path, changesetExpectedAfterImage(op, row.after))
			if err != nil {
				return err
			}
			confirmed := changesetConfirmed(op, reconciled, expected)
			externalRef := asyncID
			if externalRef == "" && response != nil {
				externalRef = response.requestID
			}
			rowStatus, rowError := "applied", any(nil)
			if !confirmed {
				reason := changesetUnconfirmed(op, changesetSystem(def, rt), row.entityRef, changesetUnits(op, pack.inputs), reconciled, expected)
				rowStatus, rowError = "reconcile_required", reason
				if unconfirmed == "" {
					unconfirmed = reason
				}
			}
			if err := a.setChangesetRow(ctx, row.id, `status = $2, external_ref = $3, reconciled_image = $4::jsonb, error = $5, finished_at = now()`,
				rowStatus, nullableStringPtr(&externalRef), jsonbArg(reconciled), rowError); err != nil {
				return err
			}
			if confirmed {
				applied++
			} else {
				reconcileRequired++
			}
			return nil
		}()
		if rowErr == nil {
			continue
		}
		message := rowErr.Error()
		if firstRowError == "" {
			firstRowError = message
		}
		rowStatus, rowMessage := "failed", message
		if writeAttempted {
			reconcileRequired++
			rowStatus, rowMessage = "reconcile_required", "The write outcome needs reconciliation: "+message
		} else {
			failed++
		}
		if err := a.setChangesetRow(ctx, row.id, `status = $2, error = $3, finished_at = now()`, rowStatus, rowMessage); err != nil {
			return nil, err
		}
	}
	final := "applied"
	switch {
	case applied > 0 && (failed > 0 || reconcileRequired > 0):
		final = "partially_applied"
	case reconcileRequired > 0:
		final = "reconcile_required"
	case failed > 0:
		final = "failed"
	}
	if _, err := a.DB.Exec(ctx, `
		update action_changeset set status = $2, executed_at = now(), reconciled_at = now(), updated_at = now()
		 where id::text = $1`, changesetID, final); err != nil {
		return nil, err
	}
	var auditAsync any
	if asyncID != "" {
		auditAsync = asyncID
	}
	a.recordAudit(ctx, auditEvent{
		OrgID:      req.OrgID,
		EntityKind: "action_changeset",
		EntityID:   changesetID,
		Event:      "execution:" + final,
		Payload: map[string]any{
			"operation":         operationID,
			"applied":           applied,
			"failed":            failed,
			"reconcileRequired": reconcileRequired,
			"bulkUuid":          auditAsync,
		},
	})
	if ruleID, _ := req.Payload.vals["auto_rule_id"].(string); ruleID != "" && final != "failed" {
		if _, err := a.DB.Exec(ctx, `
			update pack_auto_rule set last_fired_at = now(), updated_at = now()
			 where id::text = $1 and org_id = $2 and pack_id = $3`, ruleID, req.OrgID, packID); err != nil {
			return nil, err
		}
	}
	if final == "failed" {
		if firstRowError != "" {
			return nil, fmt.Errorf("No row of this %s change was applied. First problem: %s", rt.packName, firstRowError)
		}
		return nil, fmt.Errorf("No row of this %s change was applied.", rt.packName)
	}
	outcomeStatus := final
	if final == "applied" {
		outcomeStatus = "succeeded"
	}
	externalRef := changesetID
	if asyncID != "" {
		externalRef = asyncID
	}
	result := jsObjOf(
		"changeset_id", changesetID,
		"status", final,
		"row_count", float64(len(rows)),
		"applied", float64(applied),
		"failed", float64(failed),
		"reconcile_required", float64(reconcileRequired),
		"bulk_uuid", auditAsync,
		"bulk_status_recorded", asyncStatus != nil,
	)
	if rt.receipt != nil {
		result.set(rt.receipt.Name, a.changesetReceipt(ctx, rt, req.OrgID))
	}
	result.set("retry", "never")
	if final == "applied" {
		message := changesetDoneMessage(op, rows, def.Adapter.MinimizePreview, changesetUnits(op, pack.inputs))
		if inverseOf == "" && op.Reversible && op.InverseOperation != "" && a.packHasUndo(ctx, req.OrgID, packID) {
			message += " To undo this change, ask in chat."
			result.set("undo", "Ask to undo this change with the undo action of the pack and this changeset_id.")
		}
		result.set("message", message)
	} else if unconfirmed != "" {
		result.set("message", unconfirmed)
	}
	return &actionExecutionOutcome{
		Status:             outcomeStatus,
		CommandOrOperation: &operationID,
		ExternalRef:        &externalRef,
		ChangesetID:        &changesetID,
		Result:             result,
	}, nil
}

var changesetAsyncPoll = time.Second

// executePackHandoff stores evidence for a person to finish the operation
// outside OpenNeko. It never calls the source.
func (a *API) executePackHandoff(ctx context.Context, req *actionRequestRecord) (*actionExecutionOutcome, error) {
	def, err := a.changesetDefinitionFor(ctx, req.OrgID, req.Kind)
	if err != nil {
		return nil, err
	}
	packID, err := a.actionPackID(ctx, req.OrgID, req.Kind)
	if err != nil {
		return nil, err
	}
	pack, err := a.loadInstalledPack(ctx, req.OrgID, packID)
	if err != nil {
		return nil, err
	}
	if def != nil && def.outdated() {
		return nil, packUpdateNeeded(pack.name)
	}
	completeIn := pack.name
	if pack.bundle.Controls != nil && pack.bundle.Controls.CompleteIn != "" {
		completeIn = pack.bundle.Controls.CompleteIn
	}
	kind, _ := req.Payload.vals["handoff_kind"].(string)
	entityRef, _ := req.Payload.vals["entity_ref"].(string)
	draft, evidence := asJSObj(req.Payload.vals["draft"]), asJSObj(req.Payload.vals["evidence"])
	if def == nil || !slices.Contains(def.Adapter.HandoffKinds, kind) || entityRef == "" || draft == nil || evidence == nil {
		return nil, errors.New("The handoff needs a known kind, a record reference, a draft and evidence. Prepare it again with all four.")
	}
	var id string
	if err := a.DB.QueryRow(ctx, `
		insert into pack_handoff (org_id, pack_id, action_request_id, kind, entity_ref, status, draft, evidence)
		values ($1, $7, $2::uuid, $3, $4, 'ready_for_human', $5::jsonb, $6::jsonb)
		returning id::text`, req.OrgID, req.ID, kind, entityRef, jsStringify(draft, false), jsStringify(evidence, false), packID).Scan(&id); err != nil {
		return nil, err
	}
	a.recordAudit(ctx, auditEvent{
		OrgID:      req.OrgID,
		EntityKind: "pack_handoff",
		EntityID:   id,
		Event:      "ready_for_human",
		Payload:    map[string]any{"packId": packID, "kind": kind, "entityRef": entityRef, "executePath": false},
	})
	command := packID + "_admin_handoff"
	return &actionExecutionOutcome{
		Status:             "succeeded",
		CommandOrOperation: &command,
		ExternalRef:        &id,
		Result: jsObjOf(
			"handoff_id", id,
			"status", "ready_for_human",
			"execute_path", false,
			"next_step", "A person completes this operation in "+completeIn+".",
			"message", "OpenNeko sent nothing and moved no money. A person must do this task in "+completeIn+".",
		),
	}, nil
}
