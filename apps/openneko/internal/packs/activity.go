package packs

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

var (
	localAcceptanceRuleRe   = regexp.MustCompile(`(?i)^Local acceptance(?:\s|$)`)
	legacyAcceptanceSummary = regexp.MustCompile(`(?i)^(?:Undo:\s*)?Acceptance\b`)
	undoPrefixRe            = regexp.MustCompile(`(?i)^Undo:\s*`)
)

// IsTestRule reports whether an automatic rule came from a local acceptance
// check.
func IsTestRule(name string, compiledPolicy any) bool {
	var source any
	if m, ok := asStringMap(compiledPolicy); ok {
		source = m["source"]
	}
	return source == "acceptance_test" || localAcceptanceRuleRe.MatchString(name)
}

// ActivityChange is the text of one kind of change. Each text can hold
// {items}, the count with the noun, {area} and {areaLower}.
type ActivityChange struct {
	Domains           []string         `json:"domains,omitempty"`
	OperationPrefix   string           `json:"operationPrefix,omitempty"`
	OperationContains string           `json:"operationContains,omitempty"`
	AnyOf             []ActivityChange `json:"anyOf,omitempty"`
	RowField          string           `json:"rowField,omitempty"`
	Request           string           `json:"request"`
	Completed         string           `json:"completed"`
	CompletedMany     string           `json:"completedMany,omitempty"`
	Reverted          string           `json:"reverted"`
	RevertedMany      string           `json:"revertedMany,omitempty"`
	CompletedText     string           `json:"completedText"`
	RevertedText      string           `json:"revertedText"`
	Noun              string           `json:"noun"`
	Nouns             string           `json:"nouns,omitempty"`
	State             string           `json:"state"`
}

type ActivityHandoffText struct {
	Title       string `json:"title"`
	Description string `json:"description"`
}

// ActivityLabels is the activity section of a pack's controls file: the
// words a person sees for the pack's changes and handoffs.
type ActivityLabels struct {
	App         string                         `json:"app"`
	Areas       map[string]string              `json:"areas"`
	Changes     []ActivityChange               `json:"changes"`
	Fallback    ActivityChange                 `json:"fallback"`
	HandoffArea string                         `json:"handoffArea"`
	Handoffs    map[string]ActivityHandoffText `json:"handoffs"`
	Handoff     ActivityHandoffText            `json:"handoff"`
	Readiness   map[string]string              `json:"readiness"`
}

type ActivityRow struct {
	EntityRef   string `json:"entityRef"`
	BeforeImage any    `json:"beforeImage"`
	AfterImage  any    `json:"afterImage"`
}

type ActivityChangeset struct {
	ID            string         `json:"id"`
	Domain        string         `json:"domain"`
	OperationID   string         `json:"operationId"`
	ExecutionMode string         `json:"executionMode"`
	Status        string         `json:"status"`
	Summary       string         `json:"summary"`
	BulkUUID      *string        `json:"bulkUuid"`
	InverseOfID   *string        `json:"inverseOfId"`
	Scope         map[string]any `json:"scope"`
	CapSnapshot   map[string]any `json:"capSnapshot"`
	CreatedAt     string         `json:"createdAt"`
	ReconciledAt  *string        `json:"reconciledAt"`
	Rows          []ActivityRow  `json:"rows"`
	Detail        string         `json:"detail,omitempty"`
}

type ActivityHandoff struct {
	ID          string         `json:"id"`
	Kind        string         `json:"kind"`
	EntityRef   string         `json:"entityRef"`
	Status      string         `json:"status"`
	Draft       map[string]any `json:"draft"`
	Evidence    map[string]any `json:"evidence"`
	CreatedAt   string         `json:"createdAt"`
	CompletedAt *string        `json:"completedAt"`
}

type ActivityTechnical struct {
	Reference          string  `json:"reference"`
	Area               string  `json:"area"`
	Operation          string  `json:"operation"`
	Execution          string  `json:"execution"`
	OriginalRequest    string  `json:"originalRequest"`
	BulkReference      *string `json:"bulkReference"`
	InverseOfReference *string `json:"inverseOfReference"`
}

type ActivityItem struct {
	ID            string            `json:"id"`
	Kind          string            `json:"kind"`
	Title         string            `json:"title"`
	Description   string            `json:"description"`
	Outcome       string            `json:"outcome"`
	OutcomeLabel  string            `json:"outcomeLabel"`
	AffectedCount int               `json:"affectedCount"`
	Source        string            `json:"source"`
	SourceLabel   string            `json:"sourceLabel"`
	IsTest        bool              `json:"isTest"`
	OccurredAt    string            `json:"occurredAt"`
	CurrentState  *string           `json:"currentState"`
	Technical     ActivityTechnical `json:"technical"`
}

func (c ActivityChange) matches(cs ActivityChangeset) bool {
	if len(c.Domains) > 0 && !slices.Contains(c.Domains, cs.Domain) {
		return false
	}
	if c.OperationPrefix != "" && !strings.HasPrefix(cs.OperationID, c.OperationPrefix) {
		return false
	}
	if c.OperationContains != "" && !strings.Contains(cs.OperationID, c.OperationContains) {
		return false
	}
	if c.RowField != "" && !slices.ContainsFunc(cs.Rows, func(row ActivityRow) bool {
		return hasKey(row.AfterImage, c.RowField) || hasKey(row.BeforeImage, c.RowField)
	}) {
		return false
	}
	return len(c.AnyOf) == 0 || slices.ContainsFunc(c.AnyOf, func(alt ActivityChange) bool { return alt.matches(cs) })
}

func (l *ActivityLabels) area(domain string) string {
	if l != nil && l.Areas[domain] != "" {
		return l.Areas[domain]
	}
	return ""
}

type changeText struct {
	request, completedTitle, revertedTitle, completedDescription, revertedDescription, currentState string
}

func (l *ActivityLabels) describe(cs ActivityChangeset) changeText {
	change := ActivityChange{}
	found := false
	if l != nil {
		for _, c := range l.Changes {
			if c.matches(cs) {
				change, found = c, true
				break
			}
		}
		if !found {
			change = l.Fallback
		}
	}
	count := len(cs.Rows)
	area := l.area(cs.Domain)
	if area == "" {
		area = cmpText(l.area("*"), cs.Domain)
	}
	items := plural(count, cmpText(change.Noun, "change"), change.Nouns)
	fill := func(text string) string {
		return strings.NewReplacer("{items}", items, "{area}", area, "{areaLower}", strings.ToLower(area)).Replace(text)
	}
	completed, reverted := change.Completed, change.Reverted
	if count != 1 {
		completed, reverted = cmpText(change.CompletedMany, completed), cmpText(change.RevertedMany, reverted)
	}
	return changeText{
		request:              fill(cmpText(change.Request, "{area} update")),
		completedTitle:       fill(cmpText(completed, "{area} updated")),
		revertedTitle:        fill(cmpText(reverted, "{area} restored")),
		completedDescription: fill(cmpText(change.CompletedText, "Completed {items}.")),
		revertedDescription:  fill(cmpText(change.RevertedText, "Restored the original state for {items}.")),
		currentState:         fill(cmpText(change.State, "No current {areaLower} change")),
	}
}

func cmpText(v, fallback string) string {
	if v != "" {
		return v
	}
	return fallback
}

func changesetSource(cs ActivityChangeset) (string, string, bool) {
	if cs.Scope["activityOrigin"] == "acceptance_test" || legacyAcceptanceSummary.MatchString(cs.Summary) {
		return "test", "Local test", true
	}
	if _, ok := cs.CapSnapshot["autoRuleId"].(string); ok {
		return "automatic_rule", "Automatic rule", false
	}
	return "requested_change", "Requested change", false
}

func (l *ActivityLabels) app() string {
	if l == nil || l.App == "" {
		return "the connected system"
	}
	return l.App
}

func (l *ActivityLabels) statusPresentation(cs ActivityChangeset, change changeText) (title, desc, outcome, outcomeLabel string, currentState *string) {
	app := l.app()
	reverted, completed := change.revertedDescription, change.completedDescription
	review := "An administrator needs to review this change before anything is updated in " + app + "."
	if cs.Detail != "" {
		reverted, completed, review = cs.Detail, cs.Detail, cs.Detail+" "+review
	}
	if cs.InverseOfID != nil && *cs.InverseOfID != "" && cs.Status == "applied" {
		return change.revertedTitle, reverted, "reverted", "Reverted", strPtr(change.currentState)
	}
	switch cs.Status {
	case "applied":
		return change.completedTitle, completed, "completed", "Completed", nil
	case "pending_approval", "previewed":
		return change.request + " awaiting approval", review,
			"awaiting_approval", "Awaiting approval", strPtr("Nothing changed yet")
	case "approved", "executing":
		return change.request + " in progress", app + " is applying the approved change now.", "in_progress", "In progress", nil
	case "partially_applied", "reconcile_required":
		return change.request + " needs attention",
			app + " could not confirm every requested update. Review the technical details before trying again.",
			"needs_attention", "Needs attention", strPtr("Current state needs review")
	case "failed":
		return change.request + " failed", "The requested change could not be completed in " + app + ".",
			"failed", "Failed", strPtr("Current data in " + app + " was not confirmed")
	}
	return change.request + " cancelled", "The requested change was cancelled before it completed.",
		"cancelled", "Cancelled", strPtr("Nothing changed")
}

func (l *ActivityLabels) changeActivity(cs ActivityChangeset) ActivityItem {
	change := l.describe(cs)
	title, desc, outcome, outcomeLabel, currentState := l.statusPresentation(cs, change)
	source, sourceLabel, isTest := changesetSource(cs)
	occurredAt := cs.CreatedAt
	if cs.ReconciledAt != nil && *cs.ReconciledAt != "" {
		occurredAt = *cs.ReconciledAt
	}
	return ActivityItem{
		ID:            cs.ID,
		Kind:          "change",
		Title:         title,
		Description:   desc,
		Outcome:       outcome,
		OutcomeLabel:  outcomeLabel,
		AffectedCount: len(cs.Rows),
		Source:        source,
		SourceLabel:   sourceLabel,
		IsTest:        isTest,
		OccurredAt:    occurredAt,
		CurrentState:  currentState,
		Technical: ActivityTechnical{
			Reference:          cs.ID,
			Area:               cmpText(l.area(cs.Domain), cs.Domain),
			Operation:          cs.OperationID,
			Execution:          cs.ExecutionMode,
			OriginalRequest:    undoPrefixRe.ReplaceAllString(cs.Summary, ""),
			BulkReference:      cs.BulkUUID,
			InverseOfReference: cs.InverseOfID,
		},
	}
}

func (l *ActivityLabels) handoffActivity(h ActivityHandoff, completeIn string) ActivityItem {
	app := l.app()
	text := ActivityHandoffText{Title: app + " task ready for review", Description: "Review the evidence and complete this task in " + completeIn + "."}
	if l != nil {
		if t, ok := l.Handoffs[h.Kind]; ok {
			text = t
		} else if l.Handoff.Title != "" {
			text = l.Handoff
		}
	}
	completed := h.Status == "completed_by_human"
	cancelled := h.Status == "cancelled"
	reason := ""
	if r, exists := h.Evidence["reason"]; exists && r != nil {
		reason = fmt.Sprint(r)
	}
	isTest := h.Draft["testOnly"] == true || strings.Contains(reason, "acceptance")
	title := text.Title
	if completed {
		title = strings.Replace(title, "ready", "completed", 1)
	}
	outcome, outcomeLabel := "awaiting_approval", "Action needed"
	if cancelled {
		outcome, outcomeLabel = "cancelled", "Cancelled"
	} else if completed {
		outcome, outcomeLabel = "completed", "Completed"
	}
	source, sourceLabel := "requested_change", "Requested change"
	if isTest {
		source, sourceLabel = "test", "Local test"
	}
	occurredAt := h.CreatedAt
	if h.CompletedAt != nil && *h.CompletedAt != "" {
		occurredAt = *h.CompletedAt
	}
	var currentState *string
	if !completed {
		currentState = strPtr("OpenNeko did not change " + app)
	}
	area := "Handoff"
	if l != nil && l.HandoffArea != "" {
		area = l.HandoffArea
	}
	return ActivityItem{
		ID:            h.ID,
		Kind:          "handoff",
		Title:         title,
		Description:   text.Description,
		Outcome:       outcome,
		OutcomeLabel:  outcomeLabel,
		AffectedCount: 1,
		Source:        source,
		SourceLabel:   sourceLabel,
		IsTest:        isTest,
		OccurredAt:    occurredAt,
		CurrentState:  currentState,
		Technical: ActivityTechnical{
			Reference:       h.ID,
			Area:            area,
			Operation:       h.Kind,
			Execution:       "Complete in " + completeIn,
			OriginalRequest: h.EntityRef,
		},
	}
}

func activityTimestamp(s string) int64 {
	if t, ok := parseJSDate(s); ok {
		return t.UnixMilli()
	}
	return 0
}

// BuildActivity lists the changes and handoffs of a pack in the words that
// the pack's controls declare, newest first. A change that a later undo
// reverted shows once, as the undo.
func BuildActivity(c *Controls, changesets []ActivityChangeset, handoffs []ActivityHandoff) []ActivityItem {
	var labels *ActivityLabels
	completeIn := "the connected system"
	if c != nil {
		labels = c.Activity
		completeIn = cmpText(c.CompleteIn, completeIn)
	}
	reverted := map[string]bool{}
	for _, cs := range changesets {
		if cs.InverseOfID != nil && *cs.InverseOfID != "" && cs.Status == "applied" {
			reverted[*cs.InverseOfID] = true
		}
	}
	items := make([]ActivityItem, 0, len(changesets)+len(handoffs))
	for _, cs := range changesets {
		if !reverted[cs.ID] {
			items = append(items, labels.changeActivity(cs))
		}
	}
	for _, h := range handoffs {
		items = append(items, labels.handoffActivity(h, completeIn))
	}
	slices.SortStableFunc(items, func(left, right ActivityItem) int {
		lt, rt := activityTimestamp(left.OccurredAt), activityTimestamp(right.OccurredAt)
		if rt > lt {
			return 1
		}
		if rt < lt {
			return -1
		}
		return 0
	})
	return items
}

// ReadinessDetail is the declared text for a readiness reason.
func (c *Controls) ReadinessDetail(reason string) string {
	if c != nil && c.Activity != nil {
		if text, ok := c.Activity.Readiness[reason]; ok {
			return text
		}
		if text, ok := c.Activity.Readiness["unknown"]; ok {
			return text
		}
	}
	return "View-only access could not be checked because the reporting connection is unavailable."
}
