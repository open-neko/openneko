package webfront

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/parser"
	"gopkg.in/yaml.v3"
)

const graphjinAPIMutationKind = "graphjin.api_mutation"

type graphjinMutationPlan struct {
	source, operation, method, path string
	title                           string
	labels                          map[string]string
	body                            any
	query                           string
	variables                       map[string]any
	savedQuery, namespace           string
}

func (p *graphjinMutationPlan) payload() *jsObj {
	out := jsObjOf("source", p.source, "operation", p.operation, "method", p.method, "path", p.path,
		"body", jsValueOf(p.body), "query", p.query)
	if p.title != "" {
		out.set("title", p.title)
	}
	if len(p.labels) > 0 {
		out.set("labels", jsValueOf(p.labels))
	}
	if p.variables != nil {
		out.set("variables", jsValueOf(p.variables))
	}
	if p.savedQuery != "" {
		out.set("savedQuery", p.savedQuery)
		if p.namespace != "" {
			out.set("namespace", p.namespace)
		}
	}
	return out
}

type graphjinAPIOperation struct {
	source, spec, operationID string
	specsDir                  string
}

func assertDatabaseSourcesReadOnly(root *yaml.Node) error {
	sources := yamlMapValue(root, "sources")
	if sources == nil || sources.Tag == "!!null" {
		return nil
	}
	if sources.Kind != yaml.SequenceNode {
		return errors.New("DeepORG config sources must be a YAML list")
	}
	for _, item := range sources.Content {
		if item.Kind != yaml.MappingNode {
			return errors.New("DeepORG config source entries must be YAML objects")
		}
		if isNonDatabaseGrantSourceKind(strings.ToLower(yamlScalarField(item, "kind"))) {
			continue
		}
		readOnly := yamlMapValue(item, "read_only")
		var on bool
		if readOnly == nil || readOnly.Tag != "!!bool" || readOnly.Decode(&on) != nil || !on {
			return fmt.Errorf(`DeepORG database source "%s" is not read_only`, orDefault(yamlScalarField(item, "name"), "<unnamed>"))
		}
	}
	return nil
}

// configAPIOperations maps each GraphQL root field of an API source to its
// operation.
func configAPIOperations(root *yaml.Node) map[string]graphjinAPIOperation {
	out := map[string]graphjinAPIOperation{}
	sources := yamlMapValue(root, "sources")
	if sources == nil || sources.Kind != yaml.SequenceNode {
		return out
	}
	for _, source := range sources.Content {
		if source.Kind != yaml.MappingNode || strings.ToLower(yamlScalarField(source, "kind")) != "api" {
			continue
		}
		specs := yamlMapValue(source, "specs")
		if specs == nil || specs.Kind != yaml.MappingNode {
			continue
		}
		for i := 0; i+1 < len(specs.Content); i += 2 {
			operations := yamlMapValue(specs.Content[i+1], "operations")
			if operations == nil || operations.Kind != yaml.MappingNode {
				continue
			}
			for j := 0; j+1 < len(operations.Content); j += 2 {
				id := operations.Content[j].Value
				field := id
				if operations.Content[j+1].Kind == yaml.MappingNode {
					field = orDefault(yamlScalarField(operations.Content[j+1], "expose_as"), id)
				}
				out[field] = graphjinAPIOperation{source: yamlScalarField(source, "name"), spec: specs.Content[i].Value,
					operationID: id, specsDir: yamlScalarField(source, "specs_dir")}
			}
		}
	}
	return out
}

// specOperation is what an OpenAPI file says of one operation: its route,
// its summary and the titles of its request fields.
type specOperation struct {
	method, path, summary string
	titles                map[string]string
}

// readSpecOperation reads an operation from its OpenAPI file; specs_dir may
// name the DeepORG container's own folder.
func readSpecOperation(configDir string, op graphjinAPIOperation) specOperation {
	dirs := []string{}
	if op.specsDir != "" {
		if filepath.IsAbs(op.specsDir) {
			dirs = append(dirs, op.specsDir)
		} else {
			dirs = append(dirs, filepath.Join(configDir, op.specsDir))
		}
		dirs = append(dirs, filepath.Join(configDir, filepath.Base(op.specsDir)))
	}
	dirs = append(dirs, filepath.Join(configDir, "specs"))
	for _, dir := range dirs {
		for _, ext := range []string{".yaml", ".yml", ".json"} {
			raw, err := os.ReadFile(filepath.Join(dir, op.spec+ext))
			if err != nil {
				continue
			}
			var doc map[string]any
			if yaml.Unmarshal(raw, &doc) != nil {
				continue
			}
			paths, _ := doc["paths"].(map[string]any)
			for path, methods := range paths {
				methodMap, _ := methods.(map[string]any)
				for method, spec := range methodMap {
					operation, _ := spec.(map[string]any)
					if id, _ := operation["operationId"].(string); id != op.operationID {
						continue
					}
					out := specOperation{method: strings.ToUpper(method), path: path, titles: map[string]string{}}
					out.summary, _ = operation["summary"].(string)
					body, _ := operation["requestBody"].(map[string]any)
					content, _ := body["content"].(map[string]any)
					media, _ := content["application/json"].(map[string]any)
					specTitles(doc, media["schema"], out.titles, 0)
					return out
				}
			}
		}
	}
	return specOperation{}
}

// specTitles collects the title of each property in a schema and in the
// schemas that it holds.
func specTitles(doc map[string]any, schema any, titles map[string]string, depth int) {
	node, _ := schema.(map[string]any)
	if node == nil || depth > 4 {
		return
	}
	if ref, ok := node["$ref"].(string); ok {
		name, found := strings.CutPrefix(ref, "#/components/schemas/")
		components, _ := doc["components"].(map[string]any)
		schemas, _ := components["schemas"].(map[string]any)
		if found {
			specTitles(doc, schemas[name], titles, depth+1)
		}
		return
	}
	specTitles(doc, node["items"], titles, depth+1)
	props, _ := node["properties"].(map[string]any)
	for name, prop := range props {
		p, _ := prop.(map[string]any)
		if title, ok := p["title"].(string); ok && strings.TrimSpace(title) != "" {
			titles[name] = strings.TrimSpace(title)
		}
		specTitles(doc, prop, titles, depth+1)
	}
}

// planAPIMutation is planGraphjinAPIMutation on the stored configuration.
func (a *API) planAPIMutation(ctx context.Context, query string, variables map[string]any) (*graphjinMutationPlan, error) {
	if !graphqlMutationWord.MatchString(query) {
		return planGraphjinAPIMutation(nil, "", query, variables)
	}
	doc, err := a.graphjinDocument(ctx)
	if err != nil {
		return nil, err
	}
	return planGraphjinAPIMutation(doc, graphjinFolder(), query, variables)
}

// planGraphjinAPIMutation gives nil for a document with no mutation. A
// mutation passes only when the config proves every database source
// read-only and its one root field is an API operation.
func planGraphjinAPIMutation(config []byte, configDir, query string, variables map[string]any) (*graphjinMutationPlan, error) {
	doc, perr := parser.ParseQuery(&ast.Source{Input: query})
	if perr != nil {
		if graphqlMutationWord.MatchString(query) {
			return nil, errors.New("OpenNeko cannot parse the mutation")
		}
		return nil, nil
	}
	var mutation *ast.OperationDefinition
	for _, op := range doc.Operations {
		if op.Operation == ast.Mutation {
			mutation = op
		}
	}
	if mutation == nil {
		return nil, nil
	}
	if len(doc.Operations) != 1 || len(doc.Fragments) != 0 {
		return nil, errors.New("send the mutation alone, with no other operation and no fragment")
	}
	if config == nil {
		return nil, errors.New("OpenNeko cannot read the DeepORG configuration, so it cannot prove that database sources are read-only")
	}
	root, err := parseGroupGrantsYAML(string(config))
	if err != nil {
		return nil, err
	}
	if err := assertDatabaseSourcesReadOnly(root.Content[0]); err != nil {
		return nil, err
	}
	operations := configAPIOperations(root.Content[0])
	var field *ast.Field
	for _, sel := range mutation.SelectionSet {
		f, ok := sel.(*ast.Field)
		if !ok {
			return nil, errors.New("the mutation must name its fields, with no fragment")
		}
		if f.Name == "__typename" {
			continue
		}
		if _, ok := operations[f.Name]; !ok {
			return nil, fmt.Errorf("%s is not an API operation; a database source takes no mutation from a run", f.Name)
		}
		if field != nil {
			return nil, errors.New("send one API operation per mutation")
		}
		field = f
	}
	if field == nil {
		return nil, errors.New("the mutation names no API operation")
	}
	body := map[string]any{}
	for _, arg := range field.Arguments {
		v, err := arg.Value.Value(variables)
		if err != nil {
			return nil, fmt.Errorf("argument %s: %v", arg.Name, err)
		}
		body[arg.Name] = v
	}
	op := operations[field.Name]
	spec := readSpecOperation(configDir, op)
	return &graphjinMutationPlan{source: op.source, operation: field.Name, method: orDefault(spec.method, "unknown"),
		path: orDefault(spec.path, "not found in the OpenAPI file"), title: spec.summary, labels: spec.titles,
		body: body, query: query, variables: variables}, nil
}

func goVariables(v any) (map[string]any, error) {
	if v == nil {
		return nil, nil
	}
	if _, ok := v.(*jsObj); !ok {
		return nil, errors.New("variables must be an object")
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(jsStringify(v, false)), &out); err != nil {
		return nil, err
	}
	return out, nil
}

// savedQueryText asks DeepORG for a saved query; ok is false when the
// reply names no operation and no query.
func savedQueryText(ctx context.Context, ep graphjinEndpoint, name, namespace string) (operation, query string, ok bool) {
	in := jsObjOf("name", name)
	if namespace != "" {
		in.set("namespace", namespace)
	}
	result, err := graphjinMCPRequest(ctx, ep, "tools/call", jsObjOf("name", "get_saved_query", "arguments", in))
	if err != nil {
		return "", "", false
	}
	details, _ := jsGet(result, "structuredContent").(*jsObj)
	if details == nil {
		if content, ok := jsGet(result, "content").([]any); ok && len(content) > 0 {
			if text, ok := jsGet(content[0], "text").(string); ok {
				parsed, _ := jsParse([]byte(text))
				details, _ = parsed.(*jsObj)
			}
		}
	}
	operation, _ = jsGet(details, "operation").(string)
	query, _ = jsGet(details, "query").(string)
	return operation, query, operation != "" || query != ""
}

func savedQueryIsMutation(operation, query string) bool {
	return strings.EqualFold(operation, "mutation") || leadingMutation.MatchString(query)
}

// planGraphjinMutation gives nil when the call changes nothing. A saved
// query whose kind DeepORG does not give counts as a mutation.
func (r *runTools) planGraphjinMutation(ctx context.Context, in graphjinToolCall) (*graphjinMutationPlan, error) {
	if in.Name != "execute_graphql" && in.Name != "execute_saved_query" {
		return nil, nil
	}
	query := jsStringOrEmpty(jsGet(in.Arguments, "query"))
	if in.Name == "execute_graphql" && !graphqlMutationWord.MatchString(query) {
		return nil, nil
	}
	if refusal, err := r.api.savedQueryRefusal(ctx, in); err != nil || refusal != nil {
		return nil, err
	}
	if in.RunID == nil {
		return nil, errors.New("DeepORG mutation blocked: only a run can ask for a change")
	}
	if err := r.api.runHoldsDataSource(ctx, in.OrgID, in.RunID); err != nil {
		return nil, err
	}
	name, namespace := "", ""
	if in.Name == "execute_saved_query" {
		ep, err := r.api.graphjinMCPAccess(ctx, in.OrgID, in.RunID)
		if err != nil {
			return nil, err
		}
		name = jsStringOrEmpty(jsGet(in.Arguments, "name"))
		namespace, _ = jsGet(in.Arguments, "namespace").(string)
		operation, text, ok := savedQueryText(ctx, ep, name, namespace)
		if ok && !savedQueryIsMutation(operation, text) {
			return nil, nil
		}
		if !ok || text == "" {
			return nil, errors.New("DeepORG saved mutation blocked: OpenNeko cannot read the saved query")
		}
		query = text
	}
	variables, err := goVariables(jsGet(in.Arguments, "variables"))
	if err != nil {
		return nil, errors.New("DeepORG mutation blocked: " + err.Error())
	}
	plan, err := r.api.planAPIMutation(ctx, query, variables)
	if err != nil {
		return nil, errors.New("DeepORG mutation blocked: " + err.Error())
	}
	if plan == nil {
		return nil, errors.New("DeepORG saved mutation blocked: OpenNeko cannot read the saved query")
	}
	plan.savedQuery, plan.namespace = name, namespace
	return plan, nil
}

// requestGraphjinMutation turns a run's API mutation into an action request.
func (b turnBinding) requestGraphjinMutation(ctx context.Context, be toolBackend, plan *graphjinMutationPlan, intent string, display any) (any, error) {
	payload := plan.payload()
	facts := displayFacts(display)
	intent = calmCaps(strings.TrimSpace(intent))
	texts := []string{intent}
	for _, f := range facts {
		texts = append(texts, jsStringOrEmpty(jsGet(f, "value")))
	}
	if number, bad := unmatchedAgentNumber(jsGet(payload, "body"), texts); bad {
		log.Printf("[action] %s.%s: the agent's text holds %s, which the order does not hold; the card shows the order", plan.source, plan.operation, number)
		intent, facts = "", nil
	}
	if intent == "" {
		intent = apiActionTitle(plan.title, plan.operation)
	}
	if len(facts) > 0 {
		payload.set("display", facts)
	}
	result, err := b.runPackAction(ctx, be, graphjinAPIMutationKind, "external", jsObjOf("payload", payload, "intent", intent))
	if err != nil {
		return nil, err
	}
	return toolResultObj(result), nil
}

// displayFacts keeps the label and value pairs that the agent gave for the
// approver.
func displayFacts(v any) []any {
	list, _ := v.([]any)
	out := []any{}
	for _, item := range list {
		label := strings.TrimSpace(jsStringOrEmpty(jsGet(item, "label")))
		value := jsGet(item, "value")
		if label == "" || value == nil || len(out) == factLinesMax {
			continue
		}
		out = append(out, jsObjOf("label", calmCaps(factValue(label)), "value", calmCaps(factValue(value))))
	}
	return out
}

// executeGraphjinAPIMutation checks the approved mutation again and sends
// it under the identity of the run that asked for it.
func (a *API) executeGraphjinAPIMutation(ctx context.Context, req *actionRequestRecord) (*actionExecutionOutcome, error) {
	if req.WorkRunID == nil || *req.WorkRunID == "" {
		return nil, errors.New("a DeepORG API mutation needs the run that asked for it")
	}
	query, _ := req.Payload.vals["query"].(string)
	saved, _ := req.Payload.vals["savedQuery"].(string)
	namespace, _ := req.Payload.vals["namespace"].(string)
	variables, err := goVariables(req.Payload.vals["variables"])
	if err != nil {
		return nil, err
	}
	plan, err := a.planAPIMutation(ctx, query, variables)
	if err == nil && plan == nil {
		err = errors.New("the request holds no mutation")
	}
	if err != nil {
		return nil, errors.New("DeepORG mutation blocked: " + err.Error())
	}
	if plan.source != req.Payload.vals["source"] || plan.operation != req.Payload.vals["operation"] {
		return nil, errors.New("DeepORG mutation blocked: the operation differs from the approved one")
	}
	ep, err := a.graphjinMCPAccess(ctx, req.OrgID, req.WorkRunID)
	if err != nil {
		return nil, err
	}
	tool, args := "execute_graphql", jsObjOf("query", query)
	if saved != "" {
		if _, text, _ := savedQueryText(ctx, ep, saved, namespace); text != query {
			return nil, errors.New("DeepORG mutation blocked: the saved query changed after the approval")
		}
		tool, args = "execute_saved_query", jsObjOf("name", saved)
		if namespace != "" {
			args.set("namespace", namespace)
		}
	}
	if v, ok := req.Payload.vals["variables"]; ok {
		args.set("variables", v)
	}
	result, err := callGraphjinMCPTool(ctx, ep, tool, args)
	if err != nil {
		return nil, err
	}
	message := apiReplyMessage(result)
	if jsGet(result, "isError") == true || graphjinReplyHasErrors(result) {
		log.Printf("[action] %s.%s was refused: %s", plan.source, plan.operation, factValue(jsStringify(result, false)))
		refusal := apiActionTitle(plan.title, plan.operation) + " did not go through. The company system turned it down."
		if message != "" {
			refusal = apiActionTitle(plan.title, plan.operation) + " did not go through. " + message
		}
		return nil, errors.New(refusal)
	}
	operation := plan.source + "." + plan.operation
	out := jsObjOf("graphjin", result)
	if message != "" {
		out = jsObjOf("message", message, "graphjin", result)
	}
	return &actionExecutionOutcome{Status: "succeeded", CommandOrOperation: &operation, Result: out}, nil
}

// apiReplyMessage is the message field of the API's reply, a sentence for
// a person, when the reply has one.
func apiReplyMessage(result any) string {
	replies := []any{jsGet(result, "structuredContent")}
	content, _ := jsGet(result, "content").([]any)
	for _, item := range content {
		text, _ := jsGet(item, "text").(string)
		parsed, _ := jsParse([]byte(text))
		replies = append(replies, parsed)
	}
	for _, reply := range replies {
		data, _ := jsGet(reply, "data").(*jsObj)
		if data == nil {
			continue
		}
		for _, k := range data.ordered() {
			if msg, ok := jsGet(jsGet(data.vals[k], "response_json"), "message").(string); ok && strings.TrimSpace(msg) != "" {
				return factValue(msg)
			}
		}
	}
	return ""
}

func graphjinReplyHasErrors(result any) bool {
	content, _ := jsGet(result, "content").([]any)
	for _, item := range content {
		text, _ := jsGet(item, "text").(string)
		parsed, _ := jsParse([]byte(text))
		if list, ok := jsGet(parsed, "errors").([]any); ok && len(list) > 0 {
			return true
		}
	}
	if list, ok := jsGet(jsGet(result, "structuredContent"), "errors").([]any); ok && len(list) > 0 {
		return true
	}
	return false
}
