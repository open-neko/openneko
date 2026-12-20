package packs

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
)

type DomainControl struct {
	Domain       string `json:"domain"`
	RiskClass    int    `json:"riskClass"`
	Enabled      bool   `json:"enabled"`
	EnabledInput string `json:"enabledInput,omitempty"`
}

type AttributeClassification struct {
	Domain     string `json:"domain"`
	EntityType string `json:"entityType"`
	Attribute  string `json:"attribute"`
	RiskClass  int    `json:"riskClass"`
	Category   string `json:"category"`
	Rationale  string `json:"rationale"`
}

type Cap struct {
	Key     string  `json:"key"`
	Default float64 `json:"default"`
	Input   string  `json:"input,omitempty"`
}

type CapBlock struct {
	AtLeast float64 `json:"atLeast"`
	Message string  `json:"message"`
}

// CapRule is one check of a change against a cap. Kind is rows, delta,
// ceiling, date_span, exposure or daily_exposure.
type CapRule struct {
	Kind           string    `json:"kind"`
	Cap            string    `json:"cap"`
	Domains        []string  `json:"domains,omitempty"`
	SkipOperations []string  `json:"skipOperations,omitempty"`
	Fields         []string  `json:"fields,omitempty"`
	Message        string    `json:"message,omitempty"`
	Block          *CapBlock `json:"block,omitempty"`
	Merge          string    `json:"merge,omitempty"`
	From           string    `json:"from,omitempty"`
	To             string    `json:"to,omitempty"`
	Required       string    `json:"required,omitempty"`
}

type AutoRules struct {
	DailyCap string `json:"dailyCap"`
}

type AttributePairs struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Controls is the controls file of a pack: the domains an administrator
// turns on, the operations a person must finish, the reviewed attributes,
// the caps and their rules, and the runtime values of metrics and watchers.
type Controls struct {
	Domains          []DomainControl           `json:"domains"`
	HandoffOnly      []string                  `json:"handoffOnly"`
	CompleteIn       string                    `json:"completeIn"`
	Classifications  []AttributeClassification `json:"classifications"`
	StructuralKeys   []string                  `json:"structuralKeys"`
	AttributePairs   *AttributePairs           `json:"attributePairs"`
	Caps             []Cap                     `json:"caps"`
	CapRules         []CapRule                 `json:"capRules"`
	AutoRules        *AutoRules                `json:"autoRules"`
	MetricRuntime    map[string]any            `json:"metricRuntime"`
	WatcherVariables map[string]any            `json:"watcherVariables"`
	Activity         *ActivityLabels           `json:"activity"`
	ReadinessHints   map[string]string         `json:"readinessHints"`

	handoff []*regexp.Regexp
	hash    string
}

var controlsRule = strictObj(
	opt("domains", array(strictObj(req("domain", str(1)), req("riskClass", enum12), req("enabled", boolean), opt("enabledInput", inputKey)), 0)),
	opt("handoffOnly", array(func(v any, path string) error {
		if err := str(1)(v, path); err != nil {
			return err
		}
		if _, err := regexp.Compile(v.(string)); err != nil {
			return issue(path, "invalid pattern")
		}
		return nil
	}, 0)),
	opt("completeIn", str(1)),
	opt("classifications", array(strictObj(
		req("domain", str(1)), req("entityType", str(1)), req("attribute", str(1)), req("riskClass", integer(0)),
		req("category", enum("financial", "pii", "content", "operational")), req("rationale", str(0)),
	), 0)),
	opt("structuralKeys", array(str(1), 0)),
	opt("attributePairs", strictObj(req("name", str(1)), req("value", str(1)))),
	opt("caps", array(strictObj(req("key", str(1)), req("default", number), opt("input", inputKey)), 0)),
	opt("capRules", array(tagged("kind", map[string]rule{
		"rows":           strictObj(req("kind", str(1)), req("cap", str(1))),
		"exposure":       strictObj(req("kind", str(1)), req("cap", str(1))),
		"daily_exposure": strictObj(req("kind", str(1)), req("cap", str(1))),
		"delta": strictObj(req("kind", str(1)), req("cap", str(1)), req("fields", array(str(1), 1)), req("message", str(1)),
			opt("domains", array(str(1), 1))),
		"ceiling": strictObj(req("kind", str(1)), req("cap", str(1)), req("fields", array(str(1), 1)), req("message", str(1)),
			opt("domains", array(str(1), 1)), opt("block", strictObj(req("atLeast", number), req("message", str(1))))),
		"date_span": strictObj(req("kind", str(1)), req("cap", str(1)), req("from", str(1)), req("to", str(1)), req("message", str(1)),
			opt("domains", array(str(1), 1)), opt("skipOperations", array(str(1), 1)), opt("merge", str(1)), opt("required", str(1))),
	}), 0)),
	opt("autoRules", strictObj(req("dailyCap", str(1)))),
	opt("metricRuntime", anyRecord),
	opt("watcherVariables", anyRecord),
	opt("readinessHints", record(str(1), str(1))),
	opt("activity", strictObj(
		req("app", str(1)),
		opt("areas", record(str(1), str(1))),
		opt("changes", array(activityChangeRule(true), 0)),
		opt("fallback", activityChangeRule(false)),
		opt("handoffArea", str(1)),
		opt("handoffs", record(str(1), activityHandoffRule)),
		opt("handoff", activityHandoffRule),
		opt("readiness", record(str(1), str(1))),
	)),
)

var activityHandoffRule = strictObj(req("title", str(1)), req("description", str(1)))

func activityChangeRule(withMatch bool) rule {
	match := []field{
		opt("domains", array(str(1), 1)), opt("operationPrefix", str(1)), opt("operationContains", str(1)), opt("rowField", str(1)),
	}
	fields := []field{
		opt("request", str(1)), opt("completed", str(1)), opt("completedMany", str(1)), opt("reverted", str(1)), opt("revertedMany", str(1)),
		opt("completedText", str(1)), opt("revertedText", str(1)), opt("noun", str(1)), opt("nouns", str(1)), opt("state", str(1)),
	}
	if withMatch {
		fields = append(append(fields, match...), opt("anyOf", array(strictObj(match...), 1)))
	}
	return strictObj(fields...)
}

var enum12 = func(v any, path string) error {
	if f, ok := v.(float64); !ok || (f != 1 && f != 2) {
		return issue(path, "expected 1 or 2")
	}
	return nil
}

func loadControls(root, rel string, m *Manifest, artifacts []Artifact) (*Controls, error) {
	path, err := safePath(root, rel)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	parsed, err := parseYAML(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", rel, err)
	}
	if err := controlsRule(parsed, rel); err != nil {
		return nil, fmt.Errorf("invalid pack controls: %w", err)
	}
	encoded, err := json.Marshal(parsed)
	if err != nil {
		return nil, err
	}
	var c Controls
	if err := json.Unmarshal(encoded, &c); err != nil {
		return nil, fmt.Errorf("invalid pack controls: %w", err)
	}
	for i, d := range c.Domains {
		if d.EnabledInput != "" && !m.InputDeclared(d.EnabledInput) {
			return nil, fmt.Errorf("invalid pack controls: domains[%d].enabledInput must reference a declared input", i)
		}
	}
	caps := map[string]bool{}
	for i, cap := range c.Caps {
		if cap.Input != "" && !m.InputDeclared(cap.Input) {
			return nil, fmt.Errorf("invalid pack controls: caps[%d].input must reference a declared input", i)
		}
		caps[cap.Key] = true
	}
	percent := percentFieldsByDomain(artifacts)
	declared := unitFieldsByDomain(artifacts)
	for i, rule := range c.CapRules {
		if !caps[rule.Cap] {
			return nil, fmt.Errorf("invalid pack controls: capRules[%d].cap must name a declared cap", i)
		}
		if rule.Kind != "ceiling" {
			continue
		}
		for _, field := range rule.Fields {
			if !percentLikeField.MatchString(field) || slices.ContainsFunc(slices.Collect(maps.Keys(declared)), func(domain string) bool {
				return rule.applies(domain, "") && declared[domain][strings.ToLower(field)]
			}) {
				continue
			}
			return nil, fmt.Errorf("invalid pack controls: capRules[%d] caps the field %s, which looks like a percent or a discount; declare the unit of %s in the operation", i, field, field)
		}
		if rule.Block != nil && rule.Block.AtLeast <= percentFloor.AtLeast {
			continue
		}
		for _, field := range rule.Fields {
			for domain, fields := range percent {
				if rule.applies(domain, "") && fields[strings.ToLower(field)] {
					return nil, fmt.Errorf("invalid pack controls: capRules[%d] caps the percent field %s and needs a block at %s or less", i, field, numberText(percentFloor.AtLeast))
				}
			}
		}
		if strings.HasSuffix(rule.Cap, "Percent") {
			return nil, fmt.Errorf("invalid pack controls: capRules[%d] caps a percent and needs a block at %s or less", i, numberText(percentFloor.AtLeast))
		}
	}
	if c.AutoRules != nil && !caps[c.AutoRules.DailyCap] {
		return nil, errors.New("invalid pack controls: autoRules.dailyCap must name a declared cap")
	}
	for _, p := range c.HandoffOnly {
		c.handoff = append(c.handoff, regexp.MustCompile(p))
	}
	if c.hash, err = CanonicalHash(parsed); err != nil {
		return nil, err
	}
	return &c, nil
}

var percentLikeField = regexp.MustCompile(`(?i)percent|pct|discount`)

// unitFieldsByDomain lists, for each change domain, the fields that an
// operation declares a unit for.
func unitFieldsByDomain(artifacts []Artifact) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for _, a := range artifacts {
		if a.Kind != KindAction {
			continue
		}
		record := a.Record()
		domain, _ := record["domain"].(string)
		adapter, _ := record["adapter"].(map[string]any)
		operations, _ := adapter["operations"].(map[string]any)
		for _, o := range operations {
			op, _ := o.(map[string]any)
			units, _ := op["units"].(map[string]any)
			for field := range units {
				if out[domain] == nil {
					out[domain] = map[string]bool{}
				}
				out[domain][strings.ToLower(field)] = true
			}
		}
	}
	return out
}

// percentFieldsByDomain lists, for each change domain, the fields that an
// operation declares as percent, directly or through unitBy.
func percentFieldsByDomain(artifacts []Artifact) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for _, a := range artifacts {
		if a.Kind != KindAction {
			continue
		}
		record := a.Record()
		domain, _ := record["domain"].(string)
		adapter, _ := record["adapter"].(map[string]any)
		operations, _ := adapter["operations"].(map[string]any)
		for _, o := range operations {
			op, _ := o.(map[string]any)
			units, _ := op["units"].(map[string]any)
			for field, u := range units {
				unit, _ := u.(map[string]any)
				by, _ := unit["unitBy"].(map[string]any)
				values, _ := by["values"].(map[string]any)
				if unit["unit"] == "percent" || slices.Contains(slices.Collect(maps.Values(values)), any("percent")) {
					if out[domain] == nil {
						out[domain] = map[string]bool{}
					}
					out[domain][strings.ToLower(field)] = true
				}
			}
		}
	}
	return out
}

// HandoffOnlyOperation reports whether a person must finish the operation.
func (c *Controls) HandoffOnlyOperation(operationID string) bool {
	if c == nil {
		return false
	}
	for _, pattern := range c.handoff {
		if pattern.MatchString(operationID) {
			return true
		}
	}
	return false
}

// DomainEnabled is the declared default, or the value of the declared input.
func (d DomainControl) DomainEnabled(inputs map[string]any) bool {
	if d.EnabledInput == "" {
		return d.Enabled
	}
	return truthy(inputs[d.EnabledInput])
}
