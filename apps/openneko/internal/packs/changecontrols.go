package packs

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"
)

type ExecutionMode string

const (
	ApprovalRequired     ExecutionMode = "approval_required"
	ControlledAutomation ExecutionMode = "controlled_automation_eligible"
	HandoffOnly          ExecutionMode = "handoff_only"
)

// ExecutionModeFor gives the mode of a risk class: 1 needs a person, 2 can run
// automatically within the caps, 0 a person finishes outside OpenNeko.
func ExecutionModeFor(riskClass int) ExecutionMode {
	if riskClass == 1 {
		return ApprovalRequired
	}
	if riskClass == 2 {
		return ControlledAutomation
	}
	return HandoffOnly
}

// LeafAttributes lists the attribute names that a change body sets. A
// structural key only holds other attributes. A pair object names its
// attribute in the declared name field.
func (c *Controls) LeafAttributes(value any) []string {
	structural := map[string]bool{}
	var pairName, pairValue string
	if c != nil {
		for _, k := range c.StructuralKeys {
			structural[strings.ToLower(k)] = true
		}
		if c.AttributePairs != nil {
			pairName, pairValue = c.AttributePairs.Name, c.AttributePairs.Value
		}
	}
	seen := map[string]bool{}
	var visit func(item any, key string, hasKey bool)
	visit = func(item any, key string, hasKey bool) {
		if list, ok := item.([]any); ok {
			for _, child := range list {
				visit(child, key, hasKey)
			}
			return
		}
		if keys, get, ok := orderedEntries(item); ok {
			if code, ok := get(pairName).(string); ok && pairName != "" && slices.Contains(keys, pairValue) {
				seen[strings.ToLower(code)] = true
			}
			for _, k := range keys {
				visit(get(k), k, true)
			}
			return
		}
		if hasKey && key != "" && !structural[strings.ToLower(key)] {
			seen[strings.ToLower(key)] = true
		}
	}
	visit(value, "", false)
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	slices.SortFunc(out, utf16Less)
	return out
}

type ClassifiedAttr struct {
	Attribute string `json:"attribute"`
	RiskClass int    `json:"riskClass"`
	Category  string `json:"category"`
	Reviewed  bool   `json:"reviewed"`
}

type ChangeClassification struct {
	RiskClass  int              `json:"riskClass"`
	Attributes []ClassifiedAttr `json:"attributes"`
	Reasons    []string         `json:"reasons"`
}

type ClassifyInput struct {
	Domain          string
	EntityType      string
	OperationID     string
	DefaultClass    int
	Body            any
	Classifications []AttributeClassification
	Controls        *Controls
}

// ClassifyChange gives a change the lowest risk class of its attributes. An
// attribute that nobody reviewed needs a person.
func ClassifyChange(input ClassifyInput) ChangeClassification {
	if input.Controls.HandoffOnlyOperation(input.OperationID) {
		return ChangeClassification{
			RiskClass:  0,
			Attributes: []ClassifiedAttr{},
			Reasons:    []string{"This operation must be completed by a human in " + input.Controls.CompleteIn},
		}
	}
	table := input.Classifications
	if table == nil && input.Controls != nil {
		table = input.Controls.Classifications
	}
	byAttribute := map[string]AttributeClassification{}
	for _, entry := range table {
		if entry.Domain == input.Domain && (entry.EntityType == input.EntityType || entry.EntityType == "*") {
			byAttribute[strings.ToLower(entry.Attribute)] = entry
		}
	}
	riskClass := input.DefaultClass
	attributes := []ClassifiedAttr{}
	reasons := []string{}
	for _, attr := range input.Controls.LeafAttributes(input.Body) {
		entry, ok := byAttribute[attr]
		classified := ClassifiedAttr{Attribute: attr, RiskClass: 1, Category: "operational"}
		if ok {
			classified = ClassifiedAttr{Attribute: attr, RiskClass: entry.RiskClass, Category: entry.Category, Reviewed: true}
		} else {
			reasons = append(reasons, fmt.Sprintf("Unreviewed attribute %s requires administrator approval", attr))
		}
		riskClass = min(riskClass, classified.RiskClass)
		attributes = append(attributes, classified)
	}
	return ChangeClassification{RiskClass: riskClass, Attributes: attributes, Reasons: reasons}
}

// DefaultCaps is the declared default of each cap.
func (c *Controls) DefaultCaps() map[string]float64 {
	out := map[string]float64{}
	if c != nil {
		for _, cap := range c.Caps {
			out[cap.Key] = cap.Default
		}
	}
	return out
}

type ChangeRow struct {
	BeforeImage any
	AfterImage  any
}

type CapsInput struct {
	Domain            string
	OperationID       string
	RiskClass         int
	Rows              []ChangeRow
	Caps              map[string]float64
	ProjectedExposure *float64
	// ExposureToday is the money that the applied and waiting changes of
	// the domain moved in the last 24 hours.
	ExposureToday    *float64
	AutoExecution    bool
	AutoActionsToday int
	CooldownBreaches []string
	Now              time.Time
	// PercentFields names the fields of a row whose unit is percent.
	PercentFields func(row ChangeRow) []string
	// Money writes an amount of the change as money. Nil writes a plain
	// number.
	Money func(float64) string
}

type CapEvaluation struct {
	Allowed           bool           `json:"allowed"`
	RiskClass         int            `json:"riskClass"`
	Violations        []string       `json:"violations"`
	Escalations       []string       `json:"escalations"`
	ProjectedExposure *float64       `json:"projectedExposure"`
	Snapshot          map[string]any `json:"snapshot"`
}

func capText(template string, values map[string]string) string {
	for k, v := range values {
		template = strings.ReplaceAll(template, "{"+k+"}", v)
	}
	return template
}

// dailyExposureFactor sets the daily money limit of a domain whose pack
// declares an exposure ceiling but no daily limit.
const dailyExposureFactor = 3

// percentFloor stops a change that sets a field of unit percent to 90 or
// more, whatever cap rules the pack declares.
var percentFloor = CapBlock{AtLeast: 90, Message: "A change of 90% or more cannot run. Make the change outside OpenNeko if you need it."}

func (r CapRule) applies(domain, operationID string) bool {
	return (len(r.Domains) == 0 || slices.Contains(r.Domains, domain)) && !slices.Contains(r.SkipOperations, operationID)
}

// DailyExposureLimit returns the lowest daily money limit that applies to an
// operation of a domain. A domain with an exposure ceiling and no daily
// limit gets dailyExposureFactor times the ceiling.
func DailyExposureLimit(c *Controls, stored map[string]float64, domain, operationID string) (float64, bool) {
	if c == nil {
		return 0, false
	}
	caps := c.DefaultCaps()
	maps.Copy(caps, stored)
	limit, declared, fallback := math.Inf(1), false, math.NaN()
	for _, rule := range c.CapRules {
		if !rule.applies(domain, operationID) {
			continue
		}
		switch rule.Kind {
		case "daily_exposure":
			declared = true
			limit = min(limit, caps[rule.Cap])
		case "exposure":
			if math.IsNaN(fallback) {
				fallback = caps[rule.Cap] * dailyExposureFactor
			}
		}
	}
	if declared {
		return limit, true
	}
	if !math.IsNaN(fallback) {
		return fallback, true
	}
	return 0, false
}

// DailyExposureViolation returns the refusal of a change that takes the
// money of the last 24 hours above the limit, or "". Money writes each
// amount; nil writes a plain number.
func DailyExposureViolation(today, moved, limit float64, money func(float64) string) string {
	if money == nil {
		money = numberText
	}
	if math.IsNaN(moved) || math.IsInf(moved, 0) {
		return ""
	}
	total := today + moved
	if total <= limit {
		return ""
	}
	return fmt.Sprintf("This change moves %s. With the changes of the last 24 hours in this area, the total is %s. The changes of one day may move %s at most. %s",
		money(moved), money(total), money(limit), "Try again later, make a smaller change, or ask an administrator to raise the limit in the pack settings.")
}

// EvaluateCaps checks a change against the declared cap rules of the pack and
// the stored cap values. A rule can raise the risk class; risk class 0 stops
// the change.
func EvaluateCaps(c *Controls, input CapsInput) CapEvaluation {
	caps := c.DefaultCaps()
	maps.Copy(caps, input.Caps)
	violations := []string{}
	escalations := []string{}
	riskClass := input.RiskClass
	var rules []CapRule
	if c != nil {
		rules = c.CapRules
	}
	if limit, ok := DailyExposureLimit(c, input.Caps, input.Domain, input.OperationID); ok {
		today, moved := input.ExposureToday, input.ProjectedExposure
		if today != nil && moved != nil {
			if v := DailyExposureViolation(*today, *moved, limit, input.Money); v != "" {
				violations = append(violations, v)
			}
		}
	}
	for _, rule := range rules {
		if !rule.applies(input.Domain, input.OperationID) {
			continue
		}
		limit := numberText(caps[rule.Cap])
		switch rule.Kind {
		case "rows":
			if float64(len(input.Rows)) > caps[rule.Cap] {
				violations = append(violations, fmt.Sprintf("This change has %d records. One change may hold %s records at most. Split it into smaller changes, or ask an administrator to raise the limit in the pack settings.", len(input.Rows), limit))
			}
		case "delta":
			pairName := ""
			if c.AttributePairs != nil {
				pairName = c.AttributePairs.Name
			}
			for _, row := range input.Rows {
				for _, pair := range pairedNumbers(row.BeforeImage, row.AfterImage, pairName, rule.Fields) {
					prior, next := pair[0], pair[1]
					if prior <= 0 {
						continue
					}
					delta := math.Abs((next - prior) / prior * 100)
					if delta > caps[rule.Cap] {
						riskClass = min(riskClass, 1)
						escalations = append(escalations, capText(rule.Message, map[string]string{"delta": jsToFixed2(delta), "cap": limit}))
					}
				}
			}
		case "ceiling":
			var values []float64
			for _, row := range input.Rows {
				values = append(values, numbersForKeys(row.AfterImage, rule.Fields...)...)
			}
			block := rule.Block
			if block != nil && slices.ContainsFunc(values, func(v float64) bool { return v >= block.AtLeast }) {
				violations = append(violations, block.Message)
				riskClass = 0
			} else if slices.ContainsFunc(values, func(v float64) bool { return v > caps[rule.Cap] }) {
				violations = append(violations, capText(rule.Message, map[string]string{"cap": limit}))
			}
		case "date_span":
			for _, row := range input.Rows {
				merged := &orderedSpread{vals: map[string]any{}}
				merged.add(row.BeforeImage)
				if keys, get, ok := orderedEntries(row.AfterImage); ok && rule.Merge != "" && slices.Contains(keys, rule.Merge) {
					merged.add(get(rule.Merge))
				} else {
					merged.add(row.AfterImage)
				}
				start := stringForKeys(merged, rule.From)
				end := stringForKeys(merged, rule.To)
				if end == "" && rule.Required != "" {
					violations = append(violations, rule.Required)
				}
				if start != "" && end != "" {
					from, okFrom := parseJSDate(start)
					to, okTo := parseJSDate(end)
					if okFrom && okTo && to.Sub(from).Hours()/24 < caps[rule.Cap] {
						violations = append(violations, capText(rule.Message, map[string]string{"cap": limit}))
					}
				}
			}
		case "exposure":
			if v := input.ProjectedExposure; v != nil && !math.IsNaN(*v) && !math.IsInf(*v, 0) && *v > caps[rule.Cap] {
				money := input.Money
				if money == nil {
					money = numberText
				}
				violations = append(violations, fmt.Sprintf("This change moves %s. One change may move %s at most. Make a smaller change, or ask an administrator to raise the limit in the pack settings.", money(*v), money(caps[rule.Cap])))
			}
		}
	}

	if input.PercentFields != nil && riskClass != 0 {
		for _, row := range input.Rows {
			fields := input.PercentFields(row)
			for i := range fields {
				fields[i] = strings.ToLower(fields[i])
			}
			if len(fields) > 0 && slices.ContainsFunc(numbersForKeys(row.AfterImage, fields...), func(v float64) bool { return v >= percentFloor.AtLeast }) {
				violations = append(violations, percentFloor.Message)
				riskClass = 0
				break
			}
		}
	}

	var projectedExposure *float64
	if input.ProjectedExposure != nil && !math.IsNaN(*input.ProjectedExposure) && !math.IsInf(*input.ProjectedExposure, 0) {
		v := *input.ProjectedExposure
		projectedExposure = &v
	}

	if input.AutoExecution {
		if riskClass != 2 {
			violations = append(violations, "This change requires administrator approval and cannot execute automatically")
		}
		if c == nil || c.AutoRules == nil {
			violations = append(violations, "This pack declares no limits for automatic changes")
		} else if float64(input.AutoActionsToday) >= caps[c.AutoRules.DailyCap] {
			violations = append(violations, fmt.Sprintf("Daily automatic-action cap of %s is exhausted", numberText(caps[c.AutoRules.DailyCap])))
		}
		for _, entity := range input.CooldownBreaches {
			violations = append(violations, "Cooldown is still active for "+entity)
		}
	}

	now := input.Now
	if now.IsZero() {
		now = time.Now()
	}
	snapshotCaps := map[string]any{}
	for k, v := range caps {
		snapshotCaps[k] = v
	}
	snapshot := map[string]any{
		"caps":             snapshotCaps,
		"evaluatedAt":      now.UTC().Format("2006-01-02T15:04:05.000Z"),
		"rowCount":         len(input.Rows),
		"autoExecution":    input.AutoExecution,
		"autoActionsToday": input.AutoActionsToday,
	}
	if input.ExposureToday != nil {
		snapshot["exposureToday"] = *input.ExposureToday
	}
	return CapEvaluation{
		Allowed:           len(violations) == 0 && riskClass != 0,
		RiskClass:         riskClass,
		Violations:        violations,
		Escalations:       escalations,
		ProjectedExposure: projectedExposure,
		Snapshot:          snapshot,
	}
}
