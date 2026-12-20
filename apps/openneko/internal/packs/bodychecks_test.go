package packs

import (
	"slices"
	"strings"
	"testing"
)

func TestBodyChecksNameTheBadField(t *testing.T) {
	action := func(checks any) map[string]any {
		return map[string]any{"key": "action.x", "targetRef": "shop.x", "kind": "shop.x", "description": "x",
			"readiness": map[string]any{"capability": "operator", "unavailableReasons": []any{"x"}}, "inputSchema": map[string]any{},
			"bodyChecks": checks,
			"adapter": map[string]any{"kind": "graphjin_api_operation", "source": "s", "spec": "s",
				"operations":       map[string]any{"send": map[string]any{"operationId": "send", "mutationRoot": "send"}},
				"ambiguousOutcome": "reconcile_required", "retry": "never"}}
	}
	ok := []any{map[string]any{"check": "safeHTML", "fields": []any{"html"}, "noun": "email"}}
	if err := ValidateArtifactContent(KindAction, action(ok), "a.yaml"); err != nil {
		t.Fatal(err)
	}
	for want, checks := range map[string]any{
		"bodyChecks[0].check: names no known check":            []any{map[string]any{"check": "trustMe"}},
		"bodyChecks[0].fields: required":                       []any{map[string]any{"check": "safeHTML"}},
		"bodyChecks[0].receiver: must be plain words":          []any{map[string]any{"check": "fetchedFields", "fields": []any{"a"}, "receiver": "<b>x</b>"}},
		"bodyChecks[0].channel: expected one of":               []any{map[string]any{"check": "channelReplyRule", "channel": "mail", "field": "to"}},
		"bodyChecks[0].fields[0]: must be one body field name": []any{map[string]any{"check": "mimeMessage", "fields": []any{"a.b"}}},
	} {
		if err := ValidateArtifactContent(KindAction, action(checks), "a.yaml"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}

func TestUpgradeChoiceNeedsAskAndAuto(t *testing.T) {
	manifest := func(input string) string {
		return "apiVersion: openneko.app/v1\nkind: SolutionPack\nmetadata: {id: p, name: P, version: 1.0.0, publisher: x, category: x}\n" +
			"compatibility: {applications: [], databases: []}\ninputs:\n" + input + "secrets: []\n" +
			"artifacts: {skills: []}\nhealth: {requiredPreflight: [], readiness: {}, postInstall: [], postWriteCanary: []}\n"
	}
	good := "  - {key: p.approval, type: enum, values: [ask, auto], default: ask, upgradeChoice: {question: Q, line: L}}\n"
	parse := func(text string) error {
		v, err := ParseYAML([]byte(text))
		if err != nil {
			return err
		}
		_, err = ParseManifest(v)
		return err
	}
	if err := parse(manifest(good)); err != nil {
		t.Fatal(err)
	}
	bad := "  - {key: p.approval, type: string, upgradeChoice: {question: Q, line: L}}\n"
	if err := parse(manifest(bad)); err == nil || !strings.Contains(err.Error(), "needs an enum input whose values hold ask and auto") {
		t.Fatalf("a string input with a choice: %v", err)
	}
}

func TestInputLabelsNameOnlyDeclaredValues(t *testing.T) {
	manifest := func(input string) (*Manifest, error) {
		v, err := ParseYAML([]byte("apiVersion: openneko.app/v1\nkind: SolutionPack\nmetadata: {id: p, name: P, version: 1.0.0, publisher: x, category: x}\n" +
			"compatibility: {applications: [], databases: []}\ninputs:\n" + input + "secrets: [{key: p.token, purpose: pack_runtime, label: Access key}]\n" +
			"artifacts: {skills: []}\nhealth: {requiredPreflight: [], readiness: {}, postInstall: [], postWriteCanary: []}\n"))
		if err != nil {
			return nil, err
		}
		return ParseManifest(v)
	}
	m, err := manifest("  - {key: p.engine, type: enum, values: [mariadb, mysql], label: Store database, valueLabels: {mariadb: MariaDB}}\n  - {key: p.port, type: integer}\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := m.UnlabeledFields(); !slices.Equal(got, []string{"p.port"}) {
		t.Fatalf("fields with no label: %v", got)
	}
	if _, err := manifest("  - {key: p.engine, type: enum, values: [mysql], label: Store database, valueLabels: {mariadb: MariaDB}}\n"); err == nil || !strings.Contains(err.Error(), "names mariadb, which is not one of the values") {
		t.Fatalf("a label for an unknown value: %v", err)
	}
}
