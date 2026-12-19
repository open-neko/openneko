package packs

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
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

// Controls is the controls file of a pack: the domains an administrator
// turns on, the operations a person must finish, and the reviewed attributes.
type Controls struct {
	Domains         []DomainControl           `json:"domains"`
	HandoffOnly     []string                  `json:"handoffOnly"`
	Classifications []AttributeClassification `json:"classifications"`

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
	opt("classifications", array(strictObj(
		req("domain", str(1)), req("entityType", str(1)), req("attribute", str(1)), req("riskClass", integer(0)),
		req("category", enum("financial", "pii", "content", "operational")), req("rationale", str(0)),
	), 0)),
)

var enum12 = func(v any, path string) error {
	if f, ok := v.(float64); !ok || (f != 1 && f != 2) {
		return issue(path, "expected 1 or 2")
	}
	return nil
}

func loadControls(root, rel string, m *Manifest) (*Controls, error) {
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
	for _, p := range c.HandoffOnly {
		c.handoff = append(c.handoff, regexp.MustCompile(p))
	}
	if c.hash, err = CanonicalHash(parsed); err != nil {
		return nil, err
	}
	return &c, nil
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
