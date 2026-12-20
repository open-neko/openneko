package packs

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
)

type Metadata struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Version   string `json:"version"`
	Publisher string `json:"publisher"`
	Category  string `json:"category"`
}

type Management struct {
	Label string `json:"label"`
	Page  string `json:"page"`
}

type Compatibility struct {
	Databases []struct {
		Engine   string `json:"engine"`
		Versions string `json:"versions"`
	} `json:"databases"`
}

type Input struct {
	Key           string            `json:"key"`
	Type          string            `json:"type"`
	Required      *bool             `json:"required,omitempty"`
	Default       any               `json:"default"`
	Discover      *bool             `json:"discover,omitempty"`
	Values        *[]any            `json:"values,omitempty"`
	Label         *string           `json:"label,omitempty"`
	Description   *string           `json:"description,omitempty"`
	ValueLabels   map[string]string `json:"valueLabels,omitempty"`
	UpgradeChoice *UpgradeChoice    `json:"upgradeChoice,omitempty"`
}

type UpgradeChoice struct {
	Question string `json:"question"`
	Line     string `json:"line"`
}

// Service declares the outside service of a pack: the door rights that its
// access key may hold and the events that it may send.
type Service struct {
	Label  string   `json:"label,omitempty"`
	Access []string `json:"access"`
	Events []string `json:"events,omitempty"`
}

const (
	RightRunWorkflows = "runWorkflows"
	RightPostMessages = "postMessages"
	RightActForPeople = "actForPeople"
	RightSendEvents   = "sendEvents"
)

// ServiceRights is the closed list of door rights that a pack service can ask for.
var ServiceRights = []string{RightRunWorkflows, RightPostMessages, RightActForPeople, RightSendEvents}

type Secret struct {
	Key      string `json:"key"`
	Purpose  string `json:"purpose"`
	Required bool   `json:"required"`
	Label    string `json:"label,omitempty"`
}

// UnlabeledFields lists the inputs and secrets that have no label, so that
// the setup form shows their key in place of words.
func (m *Manifest) UnlabeledFields() []string {
	var out []string
	for _, in := range m.Inputs {
		if in.Label == nil || strings.TrimSpace(*in.Label) == "" {
			out = append(out, in.Key)
		}
	}
	for _, s := range m.Secrets {
		if strings.TrimSpace(s.Label) == "" {
			out = append(out, s.Key)
		}
	}
	return out
}

type OAuthConnection struct {
	Key           string `json:"key"`
	ProviderLabel string `json:"providerLabel"`
	Scope         string `json:"scope"`
	Experience    *struct {
		Description       string  `json:"description"`
		SetupInstructions *string `json:"setupInstructions,omitempty"`
		HelpURL           *string `json:"helpUrl,omitempty"`
	} `json:"experience,omitempty"`
	AuthorizationURL    string             `json:"authorizationUrl"`
	TokenURL            string             `json:"tokenUrl"`
	UserInfoURL         string             `json:"userInfoUrl"`
	ClientIDInput       string             `json:"clientIdInput"`
	ClientSecret        string             `json:"clientSecret"`
	AccessToken         string             `json:"accessToken"`
	RefreshToken        string             `json:"refreshToken"`
	Scopes              []string           `json:"scopes"`
	AuthorizationParams *map[string]string `json:"authorizationParams,omitempty"`
	AccountIDField      string             `json:"accountIdField"`
	AccountLabelField   string             `json:"accountLabelField"`
}

type GraphJinArtifacts struct {
	Sources       string   `json:"sources"`
	Relationships string   `json:"relationships"`
	Specs         []string `json:"specs"`
	SavedQueries  *string  `json:"savedQueries,omitempty"`
}

type Artifacts struct {
	GraphJin  *GraphJinArtifacts `json:"graphjin,omitempty"`
	Metrics   *string            `json:"metrics,omitempty"`
	Workflows *string            `json:"workflows,omitempty"`
	Watchers  *string            `json:"watchers,omitempty"`
	Actions   *string            `json:"actions,omitempty"`
	Policies  *string            `json:"policies,omitempty"`
	Skills    []string           `json:"skills"`
}

type Health struct {
	Readiness     map[string][]string `json:"readiness"`
	ReadinessKeys []string            `json:"-"`
}

// Manifest is the parsed pack.yaml with the schema defaults applied.
type Manifest struct {
	APIVersion    string            `json:"apiVersion"`
	Kind          string            `json:"kind"`
	Metadata      Metadata          `json:"metadata"`
	Management    *Management       `json:"management,omitempty"`
	Compatibility Compatibility     `json:"compatibility"`
	Inputs        []Input           `json:"inputs"`
	Secrets       []Secret          `json:"secrets"`
	OAuth         []OAuthConnection `json:"oauth"`
	Channels      *[]string         `json:"channels,omitempty"`
	Service       *Service          `json:"service,omitempty"`
	Permissions   struct {
		Network []string          `json:"network"`
		Review  map[string]string `json:"review"`
	} `json:"permissions"`
	Artifacts Artifacts `json:"artifacts"`
	Controls  *string   `json:"controls,omitempty"`
	Probes    *string   `json:"probes,omitempty"`
	Health    Health    `json:"health"`

	// Retired names the fields of an older pack that core no longer reads.
	Retired []string `json:"-"`

	normalized map[string]any
}

var retiredManifestFields = [][2]string{
	{"compatibility", "openneko"}, {"compatibility", "graphjin"}, {"compatibility", "applications"},
	{"health", "requiredPreflight"}, {"health", "postInstall"}, {"health", "postWriteCanary"},
}

// withoutRetired is the manifest with no retired field, and the names of the
// retired fields that it held.
func withoutRetired(input any) (any, []string) {
	m, ok := input.(map[string]any)
	if !ok {
		return input, nil
	}
	out := cloneJSON(m).(map[string]any)
	var names []string
	for _, f := range retiredManifestFields {
		if parent, ok := out[f[0]].(map[string]any); ok {
			if _, has := parent[f[1]]; has {
				delete(parent, f[1])
				names = append(names, f[0]+"."+f[1])
			}
		}
	}
	return out, names
}

// Normalized is the manifest as JSON values, the input of the manifest hash.
func (m *Manifest) Normalized() map[string]any { return m.normalized }

func (m *Manifest) InputDeclared(key string) bool {
	for _, in := range m.Inputs {
		if in.Key == key {
			return true
		}
	}
	return false
}

var (
	slug         = matches(PackIDPattern, "must be a lowercase slug")
	semver       = matches(versionPattern, "must be a semantic version")
	relativePath = func(v any, path string) error {
		if err := str(1)(v, path); err != nil {
			return err
		}
		s := v.(string)
		if strings.Contains(s, `\`) {
			return issue(path, "must use forward slashes")
		}
		if strings.HasPrefix(s, "/") || containsPart(s, "..") {
			return issue(path, "must stay within the pack root")
		}
		return nil
	}
	urlString = func(v any, path string) error {
		s, ok := v.(string)
		if !ok {
			return issue(path, "expected string")
		}
		u, err := url.Parse(s)
		if err != nil || u.Scheme == "" || (u.Host == "" && u.Opaque == "") {
			return issue(path, "invalid URL")
		}
		return nil
	}
	inputKey = matches(keyPattern, "invalid key")

	manifestRule = strictObj(
		req("apiVersion", literal("openneko.app/v1")),
		req("kind", literal("SolutionPack")),
		req("metadata", strictObj(req("id", slug), req("name", str(1)), req("version", semver), req("publisher", slug), req("category", slug))),
		opt("management", strictObj(req("label", str(1)), req("page", relativePath))),
		opt("compatibility", strictObj(
			opt("databases", array(strictObj(req("engine", enum("mariadb", "mysql", "postgres")), req("versions", str(1))), 0)),
		)),
		req("inputs", array(func(v any, path string) error {
			if err := strictObj(
				req("key", inputKey),
				req("type", enum("string", "url", "integer", "enum", "timezone", "boolean")),
				opt("required", boolean),
				opt("default", scalar),
				opt("discover", boolean),
				opt("values", array(scalar, 0)),
				opt("label", strMax(1, 80)),
				opt("description", str(0)),
				opt("valueLabels", record(str(1), strMax(1, 80))),
				opt("upgradeChoice", strictObj(req("question", strMax(1, 200)), req("line", strMax(1, 500)))),
			)(v, path); err != nil {
				return err
			}
			m := v.(map[string]any)
			values, has := m["values"].([]any)
			if _, asks := m["upgradeChoice"]; asks && (m["type"] != "enum" || !slices.Contains(values, any("ask")) || !slices.Contains(values, any("auto"))) {
				return issue(join(path, "upgradeChoice"), "needs an enum input whose values hold ask and auto")
			}
			if m["type"] == "enum" && len(values) == 0 {
				return issue(join(path, "values"), "enum inputs require values")
			}
			if m["type"] != "enum" && has {
				return issue(join(path, "values"), "values are valid only for enum inputs")
			}
			labels, _ := m["valueLabels"].(map[string]any)
			for _, k := range slices.Sorted(maps.Keys(labels)) {
				if !slices.ContainsFunc(values, func(v any) bool { return fmt.Sprint(v) == k }) {
					return issue(join(path, "valueLabels"), "names %s, which is not one of the values", k)
				}
			}
			return nil
		}, 0)),
		req("secrets", array(strictObj(
			req("key", inputKey),
			req("purpose", enum("graphjin_source", "graphjin_api_auth", "pack_runtime", "pack_oauth_client", "pack_oauth_token")),
			opt("required", boolean),
			opt("label", strMax(1, 80)),
		), 0)),
		opt("oauth", array(strictObj(
			req("key", slug),
			req("providerLabel", str(1)),
			opt("scope", enum("deployment", "user")),
			opt("experience", strictObj(
				req("description", strMax(1, 500)),
				opt("setupInstructions", strMax(1, 4000)),
				opt("helpUrl", func(v any, path string) error {
					if err := urlString(v, path); err != nil {
						return err
					}
					if u, _ := url.Parse(v.(string)); u.Scheme != "https" {
						return issue(path, "help URL must use HTTPS")
					}
					return nil
				}),
			)),
			req("authorizationUrl", urlString),
			req("tokenUrl", urlString),
			req("userInfoUrl", urlString),
			req("clientIdInput", str(1)),
			req("clientSecret", str(1)),
			req("accessToken", str(1)),
			req("refreshToken", str(1)),
			req("scopes", array(str(1), 1)),
			opt("authorizationParams", record(str(0), str(0))),
			opt("accountIdField", str(1)),
			opt("accountLabelField", str(1)),
		), 0)),
		opt("channels", func(v any, path string) error {
			if err := array(enum("slack", "telegram", "hud"), 0)(v, path); err != nil {
				return err
			}
			seen := map[any]bool{}
			for _, c := range v.([]any) {
				if seen[c] {
					return issue(path, "duplicate channel")
				}
				seen[c] = true
			}
			return nil
		}),
		opt("service", serviceRule),
		opt("permissions", strictObj(opt("network", array(matches(hostPattern, "invalid host"), 0)), opt("review", record(matches(reviewKeyRe, "invalid key"), str(1))))),
		opt("controls", relativePath),
		opt("probes", relativePath),
		req("artifacts", strictObj(
			opt("graphjin", strictObj(req("sources", relativePath), req("relationships", relativePath), req("specs", array(relativePath, 0)), opt("savedQueries", relativePath))),
			opt("metrics", relativePath),
			opt("workflows", relativePath),
			opt("watchers", relativePath),
			opt("actions", relativePath),
			opt("policies", relativePath),
			req("skills", array(relativePath, 0)),
		)),
		req("health", strictObj(
			req("readiness", record(slug, array(slug, 0))),
		)),
	)
)

var serviceRule = func(v any, path string) error {
	if err := strictObj(
		opt("label", strMax(1, 80)),
		req("access", array(func(v any, path string) error {
			if s, ok := v.(string); !ok || !slices.Contains(ServiceRights, s) {
				return issue(path, "is not a right that a service can have. Use one of %s", strings.Join(ServiceRights, ", "))
			}
			return nil
		}, 1)),
		opt("events", array(matches(keyPattern, "must be a lowercase event name, such as call.ended"), 1)),
	)(v, path); err != nil {
		return err
	}
	m := v.(map[string]any)
	for _, list := range []string{"access", "events"} {
		seen := map[any]bool{}
		items, _ := m[list].([]any)
		for i, item := range items {
			if seen[item] {
				return issue(fmt.Sprintf("%s[%d]", join(path, list), i), "names %v twice", item)
			}
			seen[item] = true
		}
	}
	access, _ := m["access"].([]any)
	_, hasEvents := m["events"]
	sends := slices.Contains(access, any(RightSendEvents))
	if sends && !hasEvents {
		return issue(join(path, "events"), "list the events that the service sends, because access holds %s", RightSendEvents)
	}
	if hasEvents && !sends {
		return issue(join(path, "access"), "add %s, because the pack lists events", RightSendEvents)
	}
	return nil
}

func containsPart(path, part string) bool {
	for _, p := range strings.Split(path, "/") {
		if p == part {
			return true
		}
	}
	return false
}

// ParseManifest is parseManifest(): the schema check, the cross checks and
// the defaults.
func ParseManifest(input any) (*Manifest, error) {
	checked, retired := withoutRetired(input)
	if err := manifestRule(checked, ""); err != nil {
		return nil, fmt.Errorf("invalid pack manifest: %w", err)
	}
	normalized := cloneJSON(input).(map[string]any)
	for _, s := range normalized["secrets"].([]any) {
		secret := s.(map[string]any)
		if _, ok := secret["required"]; !ok {
			secret["required"] = true
		}
	}
	if _, ok := normalized["oauth"]; !ok {
		normalized["oauth"] = []any{}
	}
	for _, c := range normalized["oauth"].([]any) {
		conn := c.(map[string]any)
		for key, def := range map[string]string{"scope": "deployment", "accountIdField": "sub", "accountLabelField": "email"} {
			if _, ok := conn[key]; !ok {
				conn[key] = def
			}
		}
	}
	perms, ok := normalized["permissions"].(map[string]any)
	if !ok {
		perms = map[string]any{}
		normalized["permissions"] = perms
	}
	if _, ok := perms["network"]; !ok {
		perms["network"] = []any{}
	}
	raw, err := json.Marshal(normalized)
	if err != nil {
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("invalid pack manifest: %w", err)
	}
	m.normalized = normalized
	m.Retired = retired
	if err := m.crossCheck(); err != nil {
		return nil, fmt.Errorf("invalid pack manifest: %w", err)
	}
	return &m, nil
}

func (m *Manifest) crossCheck() error {
	var problems []string
	inputs, secrets := map[string]bool{}, map[string]bool{}
	for i, in := range m.Inputs {
		if inputs[in.Key] {
			problems = append(problems, fmt.Sprintf("inputs[%d].key: duplicate inputs key", i))
		}
		inputs[in.Key] = true
	}
	for i, s := range m.Secrets {
		if secrets[s.Key] {
			problems = append(problems, fmt.Sprintf("secrets[%d].key: duplicate secrets key", i))
		}
		secrets[s.Key] = true
	}
	hosts := map[string]bool{}
	for _, h := range m.Permissions.Network {
		hosts[strings.ToLower(h)] = true
	}
	connections := map[string]bool{}
	for i, c := range m.OAuth {
		at := fmt.Sprintf("oauth[%d]", i)
		if connections[c.Key] {
			problems = append(problems, at+".key: duplicate OAuth connection key")
		}
		connections[c.Key] = true
		if !inputs[c.ClientIDInput] {
			problems = append(problems, at+".clientIdInput: OAuth clientIdInput must reference a declared input")
		}
		for name, ref := range map[string]string{"clientSecret": c.ClientSecret, "accessToken": c.AccessToken, "refreshToken": c.RefreshToken} {
			if !secrets[ref] {
				problems = append(problems, fmt.Sprintf("%s.%s: OAuth %s must reference a declared secret", at, name, name))
			}
		}
		for name, raw := range map[string]string{"authorizationUrl": c.AuthorizationURL, "tokenUrl": c.TokenURL, "userInfoUrl": c.UserInfoURL} {
			u, _ := url.Parse(raw)
			if u.Scheme != "https" {
				problems = append(problems, fmt.Sprintf("%s.%s: OAuth endpoints must use HTTPS", at, name))
			}
			if !hosts[strings.ToLower(u.Hostname())] {
				problems = append(problems, fmt.Sprintf("%s.%s: OAuth endpoint host must be declared in permissions.network", at, name))
			}
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

func cloneJSON(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[k] = cloneJSON(x)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = cloneJSON(x)
		}
		return out
	}
	return v
}
