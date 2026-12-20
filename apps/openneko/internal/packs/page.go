package packs

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
)

// Page is the declared management page of a pack: cards of sections that
// core draws from a fixed list of components. It holds text only.
type Page struct {
	Title       string     `json:"title"`
	Description string     `json:"description,omitempty"`
	Shortcuts   *Shortcuts `json:"shortcuts,omitempty"`
	Cards       []PageCard `json:"cards"`

	raw  any
	hash string
}

type Shortcuts struct {
	Title       string     `json:"title"`
	Description string     `json:"description,omitempty"`
	Items       []Shortcut `json:"items"`
}

type Shortcut struct {
	Place string `json:"place"`
	Title string `json:"title"`
	Text  string `json:"text"`
}

type PageCard struct {
	Title       string        `json:"title"`
	Description string        `json:"description,omitempty"`
	Sections    []PageSection `json:"sections"`
}

type PageSection struct {
	Kind    string    `json:"kind"`
	Summary string    `json:"summary,omitempty"`
	Caps    []PageCap `json:"caps,omitempty"`
}

type PageCap struct {
	Key     string   `json:"key"`
	Label   string   `json:"label"`
	Domains []string `json:"domains,omitempty"`
}

// PageSectionKinds is the fixed list of components that a page can use.
var PageSectionKinds = []string{"checks", "domainControls", "notice", "autoRules", "activity", "handoffs"}

var (
	placeholderPattern = regexp.MustCompile(`\{([^{}]*)\}`)
	unsafeTextPattern  = regexp.MustCompile(`(?i)[<>]|://|javascript:|\{\{|\}\}`)
)

func plainText(min int) rule {
	return func(v any, path string) error {
		if err := str(min)(v, path); err != nil {
			return err
		}
		if unsafeTextPattern.MatchString(v.(string)) {
			return issue(path, "must be plain text without markup, links or templates")
		}
		return nil
	}
}

var (
	pageCheckText = strictObj(opt("label", plainText(1)), opt("ready", plainText(1)), opt("notReady", plainText(1)),
		opt("readyStatus", plainText(1)), opt("notReadyStatus", plainText(1)))
	pageSectionRules = map[string]rule{
		"checks": strictObj(req("kind", literal("checks")),
			opt("items", record(str(1), pageCheckText)),
			opt("areaChecks", strictObj(req("prefix", plainText(1)), req("label", plainText(1)),
				opt("readyStatus", plainText(1)), opt("notReadyStatus", plainText(1))))),
		"domainControls": strictObj(req("kind", literal("domainControls")),
			req("eligible", plainText(1)), req("approvalOnly", plainText(1)),
			req("automatic", plainText(1)), req("approval", plainText(1)),
			opt("enabledLabel", plainText(1)), req("autoLabel", plainText(1)),
			opt("summary", plainText(1)), opt("limitsLabel", plainText(1)),
			opt("caps", array(strictObj(req("key", str(1)), req("label", plainText(1)), opt("domains", array(str(1), 1))), 0))),
		"notice": strictObj(req("kind", literal("notice")), req("title", plainText(1)), req("text", plainText(1))),
		"autoRules": strictObj(req("kind", literal("autoRules")), req("title", plainText(1)), opt("description", plainText(1)),
			opt("areaLabel", plainText(1)), req("unavailable", plainText(1)), opt("noArea", plainText(1)),
			opt("defaults", strictObj(opt("dailyCap", integer(1)), opt("cooldownSeconds", integer(0))))),
		"activity": strictObj(req("kind", literal("activity")), req("title", plainText(1)), opt("description", plainText(1)),
			req("empty", plainText(1)), opt("limit", integer(1)),
			opt("execution", record(enum("approval_required", "controlled_automation_eligible", "handoff_only"), plainText(1))),
			opt("jobReference", plainText(1))),
		"handoffs": strictObj(req("kind", literal("handoffs")), req("title", plainText(1)), opt("description", plainText(1)),
			req("empty", plainText(1))),
	}
	pageRule = strictObj(
		req("title", plainText(1)),
		opt("description", plainText(1)),
		opt("shortcuts", strictObj(req("title", plainText(1)), opt("description", plainText(1)),
			req("items", array(strictObj(req("place", enum("chat", "workflows", "actions", "skills", "runs")),
				req("title", plainText(1)), req("text", plainText(1))), 1)))),
		req("cards", array(strictObj(req("title", plainText(1)), opt("description", plainText(1)),
			req("sections", array(pageSection, 1))), 1)),
	)
)

func pageSection(v any, path string) error {
	m, ok := v.(map[string]any)
	if !ok {
		return issue(path, "expected object")
	}
	kind, _ := m["kind"].(string)
	check, ok := pageSectionRules[kind]
	if !ok {
		return issue(join(path, "kind"), "must be one of %s", strings.Join(PageSectionKinds, ", "))
	}
	return check(v, path)
}

func loadPage(root, rel string, controls *Controls) (*Page, error) {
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
	if err := pageRule(parsed, rel); err != nil {
		return nil, fmt.Errorf("invalid pack page: %w", err)
	}
	encoded, err := json.Marshal(parsed)
	if err != nil {
		return nil, err
	}
	var p Page
	if err := json.Unmarshal(encoded, &p); err != nil {
		return nil, fmt.Errorf("invalid pack page: %w", err)
	}
	caps, domains := map[string]bool{}, map[string]bool{}
	if controls != nil {
		for _, c := range controls.Caps {
			caps[c.Key] = true
		}
		for _, d := range controls.Domains {
			domains[d.Domain] = true
		}
	}
	for i, card := range p.Cards {
		for j, section := range card.Sections {
			at := fmt.Sprintf("cards[%d].sections[%d]", i, j)
			if (section.Kind == "domainControls" || section.Kind == "autoRules") && controls == nil {
				return nil, fmt.Errorf("invalid pack page: %s needs the pack's controls file", at)
			}
			for k, c := range section.Caps {
				if !caps[c.Key] {
					return nil, fmt.Errorf("invalid pack page: %s.caps[%d].key must name a declared cap", at, k)
				}
				for _, d := range c.Domains {
					if !domains[d] {
						return nil, fmt.Errorf("invalid pack page: %s.caps[%d].domains must name declared domains", at, k)
					}
				}
			}
			for _, m := range placeholderPattern.FindAllStringSubmatch(section.Summary, -1) {
				if !caps[m[1]] {
					return nil, fmt.Errorf("invalid pack page: %s.summary can only hold declared caps", at)
				}
			}
		}
	}
	p.raw = parsed
	if p.hash, err = CanonicalHash(parsed); err != nil {
		return nil, err
	}
	return &p, nil
}

// Declaration is the page as the pack declares it.
func (p *Page) Declaration() any {
	if p == nil {
		return nil
	}
	return p.raw
}
