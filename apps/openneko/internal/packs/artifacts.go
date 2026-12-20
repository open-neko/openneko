package packs

import (
	"fmt"
	"maps"
	"regexp"
	"strings"
)

var (
	artifactKey = matches(artifactKeyRe, "invalid artifact key")
	targetRef   = matches(targetRefRe, "invalid target ref")
	gqlName     = matches(gqlNameRe, "invalid GraphQL name")
	anyRecord   = record(anyValue, anyValue)
	strRecord   = func(value rule) rule { return record(str(0), value) }

	baseFields = []field{req("key", artifactKey), req("targetRef", targetRef)}

	sourceFileRule = strictObj(req("sources", array(looseObj(opt("key", artifactKey), req("name", targetRef), req("kind", enum("database", "api"))), 1)))

	metricRule = strictObj(append(baseFields,
		req("title", str(1)), req("description", str(1)), req("role", str(1)), req("chartHint", str(1)), req("unit", str(1)),
		req("directionGood", enum("up", "down", "neutral")), req("cadence", str(1)), req("calculationNote", str(1)),
		req("execution", strictObj(
			req("mode", literal("saved_query")), req("source", str(1)), req("query", str(1)), req("result", anyRecord),
			req("freshnessSeconds", integer(1)), opt("variables", anyRecord),
		)),
	)...)

	workflowRule = strictObj(append(baseFields,
		req("name", str(1)), req("description", str(0)), req("enabled", boolean), req("status", literal("active")), req("goal", str(1)),
		req("schedule", nullable(strictObj(req("cron", str(1)), req("timezoneInput", str(1)), req("enabled", boolean)))),
		opt("networkHosts", array(str(1), 0)),
		req("outputContract", strictObj(req("kind", str(1)), req("required", array(str(0), 1)))),
	)...)

	watcherRule = strictObj(append(baseFields,
		req("name", str(1)), req("description", str(0)), req("workflow", artifactKey), req("enabled", boolean),
		req("query", str(1)), req("valuePath", str(1)), req("operator", enum("gt", "gte", "lt", "lte", "eq", "ne")),
		req("threshold", nullable(scalar)), req("cadenceSeconds", integer(1)), req("debounceSeconds", integer(0)), req("cooldownSeconds", integer(0)),
		req("severity", enum("low", "medium", "high", "critical")), req("dedupeKey", str(1)),
		opt("readinessSignals", array(str(0), 0)), opt("variables", anyRecord),
	)...)

	mappingLeaf = keyed(map[string]rule{
		"input":     strictObj(req("input", str(1))),
		"packInput": strictObj(req("packInput", str(1))),
		"const":     strictObj(req("const", nullable(scalar))),
	})

	legacyActionRule = strictObj(append(baseFields,
		req("kind", targetRef), req("description", str(1)),
		req("readiness", strictObj(req("capability", str(1)), req("unavailableReasons", array(str(0), 1)))),
		req("inputSchema", anyRecord),
		req("adapter", strictObj(
			req("kind", literal("graphjin_api_operation")), req("source", str(1)), req("operationId", str(1)), req("mutationRoot", str(1)),
			req("preconditionQuery", str(1)), req("mutationQuery", str(1)), req("reconciliationQuery", str(1)),
			req("request", strictObj(req("path", strRecord(mapping)), req("body", strRecord(mapping)))),
			req("receipt", strictObj(req("fields", array(str(0), 0)), req("redact", array(str(0), 0)))),
			req("ambiguousOutcome", literal("reconcile_required")), req("retry", literal("never")),
		)),
	)...)

	apiActionRule = strictObj(append(baseFields,
		req("kind", targetRef), req("description", str(1)),
		req("readiness", strictObj(req("capability", str(1)), req("unavailableReasons", array(str(0), 1)))),
		req("inputSchema", anyRecord), opt("example", anyRecord), opt("label", strMax(1, 80)), opt("bodyChecks", bodyChecksRule),
		opt("targets", strictObj(req("fields", array(matches(fieldPathRe, "invalid field path"), 1)), opt("as", enum("value", "email_domain")))),
		req("adapter", strictObj(
			req("kind", literal("graphjin_api_operation")), req("source", str(1)), req("spec", str(1)),
			req("operations", record(str(1), strictObj(
				req("operationId", str(1)), req("mutationRoot", gqlName), opt("reversible", boolean),
				opt("idempotencyHeader", matches(headerNameRe, "invalid header name")),
			))),
			opt("lockedBody", record(matches(bodyFieldRe, "invalid body field"), strictObj(req("input", str(1))))),
			req("ambiguousOutcome", literal("reconcile_required")), req("retry", literal("never")),
		)),
	)...)

	changesetPath     = matches(changesetPathRe, `must start with "/"`)
	changeUnit        = enum("money", "percent", "count")
	changesetMatch    = strictObj(req("read", str(1)), opt("expected", str(1)), opt("value", nullable(scalar)))
	changesetItems    = strictObj(req("read", str(1)), opt("expected", str(1)), opt("field", str(1)), opt("keys", array(str(1), 1)))
	changesetOpFields = strictObj(
		req("operationId", str(1)), req("mutationRoot", gqlName), opt("readRoot", gqlName), opt("readOperationId", str(1)),
		opt("readPath", changesetPath), opt("bodyKey", str(1)), opt("inverseOperation", str(1)), opt("entityIdField", str(1)),
		req("defaultClass", enum12), req("entityType", str(1)), req("reversible", boolean),
		req("recordLabel", strMax(1, 40)),
		opt("numericPathParams", array(str(1), 0)), opt("resultMode", enum("sync", "async_bulk")),
		opt("effect", enum("create", "update", "delete")),
		opt("identity", strictObj(req("pathParam", str(1)), req("bodyField", str(1)), req("label", str(1)))),
		opt("omitPath", boolean),
		opt("lookup", strictObj(req("label", str(1)), req("keys", array(str(1), 1)), req("collection", str(1)),
			req("query", array(strictObj(req("name", str(1)), req("value", str(1))), 1)))),
		opt("confirm", strictObj(opt("ignore", array(str(1), 1)), opt("map", record(str(1), record(str(0), scalar))),
			opt("rules", array(changesetRule, 1)))),
		opt("expect", array(keyed(map[string]rule{
			"fromPath": strictObj(req("set", str(1)), req("fromPath", str(1))),
			"read": strictObj(req("set", str(1)), req("read", strictObj(req("path", changesetPath), req("param", str(1)), req("from", str(1)),
				req("field", str(1)), opt("add", number))), req("otherwise", scalar)),
		}), 1)),
		opt("reread", changesetPath),
		opt("async", strictObj(req("idFields", array(str(1), 1)), req("statusPath", changesetPath), req("listFields", array(str(1), 1)),
			req("statusFields", array(str(1), 1)), req("terminal", array(number, 1)), req("success", array(number, 1)),
			opt("timeoutSeconds", integer(1)))),
		opt("units", record(str(1), strictObj(req("unit", enum("money", "percent", "count", "date")), opt("currencyInput", str(1)), opt("currencyField", str(1)),
			opt("unitBy", strictObj(req("field", str(1)), req("values", record(str(1), changeUnit)))),
			opt("in", array(strictObj(req("list", str(1)), opt("key", str(1)), opt("codes", array(str(1), 1)), opt("labels", record(str(1), str(1))), opt("none", record(str(1), str(1))), opt("clear", enum("null", "empty")), opt("baselines", record(str(1), str(1))), opt("with", record(str(1), array(str(1), 1)))), 1))))),
		opt("bodyFields", array(str(1), 1)),
		opt("noMoney", array(str(1), 1)),
		opt("fieldLabels", record(str(1), strMax(1, 80))),
	)
	legacyKinds         = array(matches(regexp.MustCompile(`^[a-z][a-z0-9_]*$`), "must be a lowercase adapter name"), 1)
	changesetActionRule = strictObj(append(baseFields,
		req("kind", targetRef), req("description", str(1)), req("domain", str(1)),
		req("readiness", strictObj(req("capability", str(1)), req("domain", str(1)), req("unavailableReasons", array(str(0), 1)))),
		req("inputSchema", anyRecord),
		req("adapter", tagged("kind", map[string]rule{
			"changeset": strictObj(
				req("kind", literal("changeset")), req("source", str(1)), req("spec", str(1)), req("operations", record(str(1), changesetOp)),
				req("ambiguousOutcome", literal("reconcile_required")), req("retry", literal("never")),
				opt("readPrefix", str(0)), opt("pathDefaults", record(str(1), str(0))),
				req("roles", strictObj(opt("1", gqlName), opt("2", gqlName))),
				opt("receipt", strictObj(req("name", str(1)), req("query", str(1)), req("field", gqlName))),
				opt("minimizePreview", boolean), opt("legacyKinds", legacyKinds), opt("systemLabel", strMax(1, 40)),
			),
			"changeset_undo": strictObj(req("kind", literal("changeset_undo")), opt("legacyKinds", legacyKinds)),
			"handoff": strictObj(req("kind", literal("handoff")), req("handoffKinds", array(str(1), 1)),
				opt("recordLabels", record(str(1), strMax(1, 40))), opt("legacyKinds", legacyKinds)),
		})),
	)...)

	policyRule = strictObj(append(baseFields,
		req("name", str(1)), req("description", str(0)), req("appliesToKinds", array(targetRef, 1)), req("appliesToScopes", array(targetRef, 1)),
		req("mode", enum("ask", "auto", "draft", "never")), opt("modeInput", inputKey), opt("approverRole", literal("admin")), req("priority", integer(-1e300)),
		req("enabled", boolean), req("allowedTargets", anyRecord), req("limits", anyRecord),
	)...)

	relationshipsRule = strictObj(append(baseFields,
		req("source", str(1)),
		req("relationships", array(strictObj(
			req("left", str(1)), req("right", str(1)),
			req("cardinality", enum("one_to_one", "one_to_many", "many_to_one", "many_to_many")),
		), 0)),
	)...)
)

var changesetPathRe = regexp.MustCompile(`^/`)

func changesetOp(v any, path string) error {
	if m, ok := v.(map[string]any); ok {
		if _, has := m["recordLabel"]; !has {
			name := strings.TrimPrefix(path, "adapter.operations.")
			return plainIssue(join(path, "recordLabel"), "The change operation '%s' needs a record label.", name)
		}
	}
	return changesetOpFields(v, path)
}

func changesetRule(v any, path string) error {
	return keyed(map[string]rule{
		"contains":  strictObj(req("contains", literal(true))),
		"equals":    strictObj(req("equals", changesetMatch)),
		"notEquals": strictObj(req("notEquals", changesetMatch)),
		"anyOf":     strictObj(req("anyOf", array(changesetRule, 2))),
		"anyItem":   strictObj(req("anyItem", changesetItems)),
		"eachItem":  strictObj(req("eachItem", changesetItems)),
	})(v, path)
}

// actionRule checks an action with the form that its adapter kind names.
func actionRule(v any, path string) error {
	m, _ := v.(map[string]any)
	adapter, ok := m["adapter"].(map[string]any)
	if !ok {
		return union(legacyActionRule, apiActionRule, changesetActionRule)(v, path)
	}
	switch adapter["kind"] {
	case "changeset", "changeset_undo", "handoff":
		return changesetActionRule(v, path)
	case "graphjin_api_operation":
		if _, has := adapter["spec"]; has {
			return apiActionRule(v, path)
		}
		return legacyActionRule(v, path)
	}
	return issue(join(path, "adapter.kind"), "expected one of changeset, changeset_undo, graphjin_api_operation, handoff")
}

func mapping(v any, path string) error {
	if err := mappingLeaf(v, path); err == nil {
		return nil
	}
	if err := record(str(0), mapping)(v, path); err != nil {
		return issue(path, "invalid mapping")
	}
	return nil
}

func artifactRules() map[ArtifactKind]rule {
	return map[ArtifactKind]rule{
		KindSource:        sourceFileRule,
		KindMetric:        metricRule,
		KindWorkflow:      workflowRule,
		KindWatcher:       watcherRule,
		KindAction:        actionRule,
		KindPolicy:        policyRule,
		KindRelationships: relationshipsRule,
	}
}

// ValidateArtifactContent is validateArtifactContent().
func ValidateArtifactContent(kind ArtifactKind, content any, path string) error {
	if kind == KindAction {
		if err := apiActionFieldsProblem(content); err != nil {
			return fmt.Errorf("invalid %s artifact %s: %w", kind, path, err)
		}
	}
	if m, ok := content.(map[string]any); ok && (kind == KindWorkflow || kind == KindWatcher) {
		if _, retired := m["activation"]; retired {
			content = maps.Clone(m)
			delete(content.(map[string]any), "activation")
		}
	}
	if r, ok := artifactRules()[kind]; ok {
		if err := r(content, ""); err != nil {
			return fmt.Errorf("invalid %s artifact %s: %w", kind, path, err)
		}
	}
	if kind == KindSpec {
		spec, ok := content.(map[string]any)
		_, openapi := spec["openapi"].(string)
		if !ok || !openapi || !truthy(spec["paths"]) {
			return fmt.Errorf("invalid OpenAPI artifact %s", path)
		}
	}
	return nil
}

func truthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case string:
		return t != ""
	case float64:
		return t != 0
	}
	return true
}
