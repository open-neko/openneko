package packs

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
)

// Probes is the probes file of a pack: the checks that core runs on the
// pack's sources before an install and in the doctor.
type Probes struct {
	Probes   []Probe       `json:"probes"`
	Gates    []Gate        `json:"gates"`
	Canaries []Canary      `json:"canaries"`
	Doctor   []DoctorCheck `json:"doctor"`
	// CanaryCheck is the doctor line for the canaries that passed.
	CanaryCheck *DoctorCheck `json:"canaryCheck,omitempty"`

	hash string
}

// Probe is one check on a source. Builtin names a fixed check; SQL is a
// read statement; HTTP is a GET on an API source.
type Probe struct {
	ID            string            `json:"id"`
	Source        string            `json:"source"`
	Builtin       string            `json:"builtin,omitempty"`
	SQL           string            `json:"sql,omitempty"`
	Params        []string          `json:"params,omitempty"`
	HTTP          *HTTPProbe        `json:"http,omitempty"`
	Input         string            `json:"input,omitempty"`
	Detect        string            `json:"detect,omitempty"`
	Tables        []string          `json:"tables,omitempty"`
	Expect        string            `json:"expect,omitempty"`
	WithinSeconds float64           `json:"withinSeconds,omitempty"`
	Match         string            `json:"match,omitempty"`
	Rename        map[string]string `json:"rename,omitempty"`
	Output        string            `json:"output,omitempty"`
	Outputs       map[string]string `json:"outputs,omitempty"`
	Discover      *Discover         `json:"discover,omitempty"`
	Remember      bool              `json:"remember,omitempty"`
	Messages      map[string]string `json:"messages,omitempty"`
	Soft          *SoftCheck        `json:"soft,omitempty"`
}

type HTTPProbe struct {
	Path string `json:"path"`
	Auth bool   `json:"auth,omitempty"`
}

// Discover sets inputs from the key and value columns of the rows. An input
// that already holds a value keeps it.
type Discover struct {
	Key    string            `json:"key"`
	Value  string            `json:"value"`
	Inputs map[string]string `json:"inputs"`
}

// SoftCheck makes a failed expectation a doctor finding, not an error.
type SoftCheck struct {
	Check   string `json:"check"`
	Reason  string `json:"reason"`
	Ready   string `json:"ready"`
	Blocked string `json:"blocked"`
}

// Gate is a set of access checks on an API source. Each part is one GET;
// the HTTP status gives the part its reason.
type Gate struct {
	Name        string            `json:"name"`
	Source      string            `json:"source"`
	Base        string            `json:"base,omitempty"`
	Parts       []GatePart        `json:"parts"`
	MissingAuth string            `json:"missingAuth"`
	ReadyStatus []string          `json:"readyStatus"`
	Reasons     map[string]string `json:"reasons,omitempty"`
	Otherwise   string            `json:"otherwise"`
	Unreachable string            `json:"unreachable"`
	Disabled    string            `json:"disabled,omitempty"`
	Overall     []string          `json:"overall,omitempty"`
	Check       string            `json:"check,omitempty"`
	Messages    map[string]string `json:"messages,omitempty"`
}

type GatePart struct {
	Name         string `json:"name"`
	Path         string `json:"path"`
	EnabledInput string `json:"enabledInput,omitempty"`
}

// Canary is a read through GraphJin that must return rows, or that GraphJin
// must refuse.
type Canary struct {
	ID     string `json:"id"`
	Query  string `json:"query"`
	Path   string `json:"path"`
	Expect string `json:"expect"`
	Fail   string `json:"fail"`
}

type DoctorCheck struct {
	ID    string `json:"id"`
	Ready string `json:"ready"`
}

var (
	builtinProbes = []string{"read_only_grants", "database_version", "table_prefix"}
	sqlSelect     = regexp.MustCompile(`(?is)^\s*select\s`)
	sqlRefused    = regexp.MustCompile(`(?i);|\binto\b|\bfor\s+update\b|\block\b|\bsleep\s*\(|\bbenchmark\s*\(|\bload_file\s*\(`)
	sqlTable      = regexp.MustCompile(`\{table:([A-Za-z0-9_]+)}`)
	statusText    = regexp.MustCompile(`^(?:[1-5]xx|[1-5][0-9]{2})$`)

	probeID     = matches(PackIDPattern, "must be a lowercase slug")
	doctorCheck = strictObj(req("id", probeID), req("ready", str(1)))
	probesRule  = strictObj(
		opt("probes", array(strictObj(
			req("id", probeID), req("source", str(1)),
			opt("builtin", enum(builtinProbes...)), opt("sql", str(1)), opt("params", array(inputKey, 0)),
			opt("http", strictObj(req("path", str(1)), opt("auth", boolean))),
			opt("input", inputKey), opt("detect", str(1)), opt("tables", array(str(1), 1)),
			opt("expect", enum("rows", "recent")), opt("withinSeconds", integer(1)), opt("match", str(1)),
			opt("rename", record(str(1), str(1))), opt("output", str(1)), opt("outputs", record(str(1), str(1))),
			opt("discover", strictObj(req("key", str(1)), req("value", str(1)), req("inputs", record(str(1), inputKey)))),
			opt("remember", boolean), opt("messages", record(str(1), str(1))),
			opt("soft", strictObj(req("check", probeID), req("reason", str(1)), req("ready", str(1)), req("blocked", str(1)))),
		), 0)),
		opt("gates", array(strictObj(
			req("name", probeID), req("source", str(1)), opt("base", str(1)),
			req("parts", array(strictObj(req("name", probeID), req("path", str(1)), opt("enabledInput", inputKey)), 1)),
			req("missingAuth", str(1)), req("readyStatus", array(matches(statusText, "invalid status"), 1)),
			opt("reasons", record(matches(statusText, "invalid status"), str(1))),
			req("otherwise", str(1)), req("unreachable", str(1)), opt("disabled", str(1)), opt("overall", array(str(1), 0)),
			opt("check", probeID), opt("messages", record(str(1), str(1))),
		), 0)),
		opt("canaries", array(strictObj(
			req("id", probeID), req("query", str(1)), req("path", str(1)), req("expect", enum("rows", "refused")), req("fail", str(1)),
		), 0)),
		opt("doctor", array(doctorCheck, 0)),
		opt("canaryCheck", doctorCheck),
	)
)

func loadProbes(root, rel string, m *Manifest, sources []Artifact) (*Probes, error) {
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
	if err := probesRule(parsed, rel); err != nil {
		return nil, fmt.Errorf("invalid pack probes: %w", err)
	}
	encoded, err := json.Marshal(parsed)
	if err != nil {
		return nil, err
	}
	var p Probes
	if err := json.Unmarshal(encoded, &p); err != nil {
		return nil, fmt.Errorf("invalid pack probes: %w", err)
	}
	if err := p.check(m, sources); err != nil {
		return nil, fmt.Errorf("invalid pack probes: %w", err)
	}
	if p.hash, err = CanonicalHash(parsed); err != nil {
		return nil, err
	}
	return &p, nil
}

func (p *Probes) check(m *Manifest, sources []Artifact) error {
	kinds := map[string]string{}
	for _, s := range sources {
		if s.Kind == KindSource {
			kinds[jsString(s.Record()["name"])] = jsString(s.Record()["kind"])
		}
	}
	inputs := func(keys ...string) error {
		for _, k := range keys {
			if k != "" && !m.InputDeclared(k) {
				return fmt.Errorf("input %s is not declared", k)
			}
		}
		return nil
	}
	seen := map[string]bool{}
	unique := func(id string) error {
		if seen[id] {
			return fmt.Errorf("check %s is declared twice", id)
		}
		seen[id] = true
		return nil
	}
	for _, probe := range p.Probes {
		if err := unique(probe.ID); err != nil {
			return err
		}
		ways := 0
		for _, set := range []bool{probe.Builtin != "", probe.SQL != "", probe.HTTP != nil} {
			if set {
				ways++
			}
		}
		if ways != 1 {
			return fmt.Errorf("probe %s must declare one of builtin, sql or http", probe.ID)
		}
		want := "database"
		if probe.HTTP != nil {
			want = "api"
		}
		if kinds[probe.Source] != want {
			return fmt.Errorf("probe %s must name a declared %s source", probe.ID, want)
		}
		if err := inputs(append(append([]string{}, probe.Params...), probe.Input)...); err != nil {
			return fmt.Errorf("probe %s: %w", probe.ID, err)
		}
		if probe.Discover != nil {
			for _, k := range probe.Discover.Inputs {
				if err := inputs(k); err != nil {
					return fmt.Errorf("probe %s: %w", probe.ID, err)
				}
			}
		}
		if probe.SQL != "" {
			if err := CheckProbeSQL(probe.SQL); err != nil {
				return fmt.Errorf("probe %s: %w", probe.ID, err)
			}
			if strings.Count(probe.SQL, "?") != len(probe.Params) {
				return fmt.Errorf("probe %s must give one input for each ? of its statement", probe.ID)
			}
		}
		if probe.Builtin == "table_prefix" && (probe.Detect == "" || len(probe.Tables) == 0) {
			return fmt.Errorf("probe %s must declare detect and tables", probe.ID)
		}
		if probe.HTTP != nil && !strings.HasPrefix(probe.HTTP.Path, "/") {
			return fmt.Errorf("probe %s path must start with /", probe.ID)
		}
		if probe.Match != "" {
			if _, err := regexp.Compile(probe.Match); err != nil {
				return fmt.Errorf("probe %s has an invalid match pattern", probe.ID)
			}
		}
	}
	for _, gate := range p.Gates {
		if err := unique(gate.Name); err != nil {
			return err
		}
		if kinds[gate.Source] != "api" {
			return fmt.Errorf("gate %s must name a declared api source", gate.Name)
		}
		if gate.Base != "" && !strings.HasPrefix(gate.Base, "/") {
			return fmt.Errorf("gate %s base must start with /", gate.Name)
		}
		for _, part := range gate.Parts {
			if err := unique(gate.Name + "-" + part.Name); err != nil {
				return err
			}
			if !strings.HasPrefix(part.Path, "/") {
				return fmt.Errorf("gate %s path must start with /", gate.Name)
			}
			if err := inputs(part.EnabledInput); err != nil {
				return fmt.Errorf("gate %s: %w", gate.Name, err)
			}
		}
	}
	for _, c := range p.Canaries {
		if err := unique(c.ID); err != nil {
			return err
		}
	}
	return nil
}

// CheckProbeSQL accepts one plain SELECT statement.
func CheckProbeSQL(statement string) error {
	plain := sqlTable.ReplaceAllString(statement, "t")
	if !sqlSelect.MatchString(plain) || sqlRefused.MatchString(plain) || strings.Contains(plain, "{") {
		return fmt.Errorf("a probe statement must be one plain SELECT")
	}
	return nil
}

// ProbeTables replaces each {table:name} with the quoted prefixed name.
func ProbeTables(statement, prefix string) (string, error) {
	var bad error
	out := sqlTable.ReplaceAllStringFunc(statement, func(m string) string {
		name := prefix + sqlTable.FindStringSubmatch(m)[1]
		quoted, err := quoteSQLIdentifier(name)
		if err != nil && bad == nil {
			bad = err
		}
		return quoted
	})
	return out, bad
}

var sqlIdentifier = regexp.MustCompile(`^[A-Za-z0-9_]+$`)

func quoteSQLIdentifier(value string) (string, error) {
	if !sqlIdentifier.MatchString(value) {
		return "", fmt.Errorf("invalid SQL identifier: %s", value)
	}
	return "`" + value + "`", nil
}

// CheckIDs lists every check id that the probes file declares.
func (p *Probes) CheckIDs() []string {
	if p == nil {
		return nil
	}
	var out []string
	for _, probe := range p.Probes {
		out = append(out, probe.ID)
	}
	for _, gate := range p.Gates {
		out = append(out, gate.Name)
		for _, part := range gate.Parts {
			out = append(out, gate.Name+"-"+part.Name)
		}
	}
	for _, c := range p.Canaries {
		out = append(out, c.ID)
	}
	return out
}

// GateFor is the gate of an API source, or nil.
func (p *Probes) GateFor(source string) *Gate {
	if p == nil {
		return nil
	}
	for i := range p.Gates {
		if p.Gates[i].Source == source {
			return &p.Gates[i]
		}
	}
	return nil
}

// Detail is the declared text for a gate reason.
func (g *Gate) Detail(reason string) string {
	if text, ok := g.Messages[reason]; ok && reason != "" {
		return text
	}
	return g.Messages["unknown"]
}
