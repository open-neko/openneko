package webfront

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/open-neko/neko/apps/openneko/internal/packs"
)

type packCheck struct{ id, status, detail string }

func packDoctorResult(packID, status string, checks []packCheck) *jsObj {
	list := make([]any, len(checks))
	for i, c := range checks {
		list[i] = jsObjOf("id", c.id, "status", c.status, "detail", c.detail)
	}
	return jsObjOf("packId", packID, "status", status, "checks", list)
}

// packServiceQuery is graphjinQuery() with a service token, as the pack
// preflight and the pack canaries send it.
func (a *API) packServiceQuery(ctx context.Context, endpoint, orgID, userID, query string, variables *jsObj, xRole bool) (any, error) {
	token, err := a.mintGraphjinToken(graphjinClaims{orgID: orgID, userID: userID, role: "service"}, 60*time.Second)
	if err != nil {
		return nil, err
	}
	if err := a.checkLegacyPackOAuth(ctx, orgID, endpoint); err != nil {
		return nil, err
	}
	header := http.Header{"Content-Type": {"application/json"}, "Authorization": {"Bearer " + token}}
	if xRole {
		header.Set("X-Role", "service")
	}
	if variables == nil {
		variables = &jsObj{vals: map[string]any{}}
	}
	return watcherGraphQL(ctx, endpoint, header, query, variables)
}

var defaultPackVariables = map[string]any{
	"from":        map[string]any{"kind": "seconds_ago", "seconds": float64(30 * 86400)},
	"to":          map[string]any{"kind": "now"},
	"now":         map[string]any{"kind": "now"},
	"staleBefore": map[string]any{"kind": "seconds_ago", "seconds": float64(86400)},
	"olderThan":   map[string]any{"kind": "seconds_ago", "seconds": float64(2 * 86400)},
	"threshold":   map[string]any{"kind": "literal", "value": float64(0)},
}

// packReadPreflight runs every metric, watcher and saved query of the pack
// once against the source.
func (a *API) packReadPreflight(ctx context.Context, bundle *packs.Bundle, bound map[string]string, endpoint, orgID string, inputs map[string]any) error {
	endpoint = graphjinGraphQLEndpoint(endpoint)
	now := time.Now()
	results := map[string]any{}
	exercised := map[string]bool{}
	savedQuery := func(name string) (*packs.Artifact, string, error) {
		for i, art := range bundle.Artifacts {
			if art.Kind == packs.KindSavedQuery && strings.TrimSuffix(path.Base(art.Path), path.Ext(art.Path)) == name {
				if text, ok := bound[art.Path]; ok {
					return &bundle.Artifacts[i], text, nil
				}
				if text, ok := art.Content.(string); ok {
					return &bundle.Artifacts[i], text, nil
				}
			}
		}
		return nil, "", fmt.Errorf("pack saved query %s is missing", name)
	}
	run := func(name string, variables any) (any, error) {
		if variables == nil {
			variables = defaultPackVariables
		}
		definition, err := packValue(variables, inputs, nil)
		if err != nil {
			return nil, err
		}
		resolved, err := resolveWatcherVariables(jsValueOf(definition), now)
		if err != nil {
			return nil, err
		}
		key := name + "\x00" + jsStringify(resolved, false)
		if data, ok := results[key]; ok {
			return data, nil
		}
		art, text, err := savedQuery(name)
		if err != nil {
			return nil, err
		}
		data, err := a.packServiceQuery(ctx, endpoint, orgID, "pack-preflight", text, resolved, true)
		if err == nil && data == nil {
			err = errors.New("DeepORG returned no data")
		}
		if err != nil {
			return nil, fmt.Errorf("Pack query preflight failed for saved query %q at %s: %v. Check the saved query, source operation exposure, and credentials, then upload and review the corrected pack.", name, art.Path, err)
		}
		exercised[name] = true
		results[key] = data
		return data, nil
	}
	for _, art := range bundle.Artifacts {
		value := art.Record()
		switch art.Kind {
		case packs.KindMetric:
			execution, _ := value["execution"].(map[string]any)
			name := packString(execution["query"])
			data, err := run(name, execution["variables"])
			if err != nil {
				return err
			}
			mapping, _ := execution["result"].(map[string]any)
			if p, ok := mapping["path"].(string); ok && mapping["kind"] == "scalar" {
				switch extractValueAtPath(data, p).(type) {
				case nil, jsUndefined:
					return fmt.Errorf("pack metric %s result path is missing or null", art.Key)
				}
			}
			_, document, _ := savedQuery(name)
			withDocument := map[string]any{}
			for k, v := range execution {
				withDocument[k] = v
			}
			withDocument["document"] = document
			definition := map[string]any{}
			for k, v := range value {
				definition[k] = v
			}
			definition["execution"] = withDocument
			if _, err := mapSavedQueryMetric(jsValueOf(definition), data, nil, now); err != nil {
				return err
			}
		case packs.KindWatcher:
			data, err := run(packString(value["query"]), value["variables"])
			if err != nil {
				return err
			}
			if _, missing := extractValueAtPath(data, packString(value["valuePath"])).(jsUndefined); missing {
				return fmt.Errorf("pack watcher %s result path is missing", art.Key)
			}
		}
	}
	for _, art := range bundle.Artifacts {
		name := strings.TrimSuffix(path.Base(art.Path), path.Ext(art.Path))
		if art.Kind == packs.KindSavedQuery && !exercised[name] {
			if _, err := run(name, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

// packDoctor is PackService.doctor().
func (a *API) packDoctor(ctx context.Context, orgID, packID string) (*jsObj, error) {
	existing, err := a.latestPackInstall(ctx, orgID, packID)
	if err != nil {
		return nil, err
	}
	if existing == nil || existing.Status == "removed" {
		return packDoctorResult(packID, "blocked", []packCheck{{"installation", "blocked", "pack is not installed"}}), nil
	}
	bundle, err := installedPackBundle(orgID, packID, existing)
	if err != nil {
		return nil, err
	}
	supplied := &jsObj{vals: map[string]any{}}
	for _, k := range existing.Config.ordered() {
		if bundle.Manifest.InputDeclared(k) {
			supplied.set(k, existing.Config.vals[k])
		}
	}
	prior, _ := existing.Config.vals["_runtime"].(*jsObj)
	if bundle.Probes == nil {
		check, err := a.packQueryDoctor(ctx, orgID, bundle, supplied, prior)
		if err != nil {
			log.Printf("[packs] doctor %s: %v", packID, err)
			return packDoctorResult(packID, "blocked", []packCheck{{"queries", "blocked", "Pack configuration or query preflight failed."}}), nil
		}
		return packDoctorResult(packID, "ready", []packCheck{check}), nil
	}
	return a.packProbeDoctor(ctx, orgID, packID, bundle, supplied, prior)
}

// packProbeDoctor runs the declared probes, the DeepORG canaries and the
// gates. A failed probe or canary blocks the pack; a closed gate part or a
// failed soft probe only degrades it.
func (a *API) packProbeDoctor(ctx context.Context, orgID, packID string, bundle *packs.Bundle, supplied, prior *jsObj) (*jsObj, error) {
	probes := bundle.Probes
	var checks []packCheck
	soft := map[string]bool{}
	var result *packProbeResult
	inputs, err := resolvePackInputs(bundle, supplied)
	if err == nil {
		var secretValues map[string]string
		if secretValues, err = a.resolvePackSecrets(bundle, &jsObj{vals: map[string]any{}}); err == nil {
			result, err = runPackProbes(ctx, bundle, inputs, secretValues, packProbeClient)
		}
	}
	if err != nil {
		id := "preflight"
		if len(probes.Doctor) > 0 {
			id = probes.Doctor[0].ID
		}
		checks = append(checks, packCheck{id, "blocked", err.Error()})
	} else {
		plain, _ := plainJSON(inputs).(map[string]any)
		for _, line := range probes.Doctor {
			checks = append(checks, packCheck{line.ID, "ready", renderProbeText(line.Ready, result.outputs, plain)})
		}
	}

	graphqlURL := ""
	if selection, ok := prior.lookup("source"); ok && isJSObj(selection) {
		source, err := a.resolveSelectedPackSource(ctx, orgID, plainJSON(selection).(map[string]any))
		if err != nil {
			return nil, err
		}
		graphqlURL = source.GraphqlURL
	} else if bundle.Manifest.Artifacts.GraphJin != nil {
		var url *string
		err := a.DB.QueryRow(ctx, `select graphql_url from data_source where org_id = $1 and enabled order by is_default desc, created_at limit 1`, orgID).Scan(&url)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		if url != nil {
			graphqlURL = *url
		}
	}
	stored, storeErr := a.graphjinDocument(ctx)
	if graphqlURL == "" || graphjinFolder() == "" || storeErr != nil || stored == nil {
		checks = append(checks, packCheck{"graphjin", "blocked", "customer DeepORG endpoint or stored configuration is unavailable"})
	} else if revision, err := a.packGraphjinCheck(ctx, graphjinGraphQLEndpoint(graphqlURL), orgID, probes); err != nil {
		checks = append(checks, packCheck{"graphjin", "blocked", err.Error()})
	} else {
		checks = append(checks, packCheck{"graphjin", "ready", "catalog " + revision})
		if probes.CanaryCheck != nil {
			checks = append(checks, packCheck{probes.CanaryCheck.ID, "ready", probes.CanaryCheck.Ready})
		}
	}

	for _, gate := range probes.Gates {
		if gate.Check == "" {
			continue
		}
		if result == nil {
			checks = append(checks, packCheck{gate.Check, "optional", gate.Detail("")})
			soft[gate.Check] = true
			continue
		}
		for _, part := range gate.Parts {
			reason := result.gates[gate.Name].parts[part.Name]
			status := "blocked"
			switch reason {
			case "ready":
				status = "ready"
			case cmpOr(gate.Disabled, "disabled"):
				status = "optional"
			}
			id := gate.Check + "-" + part.Name
			checks = append(checks, packCheck{id, status, gate.Detail(reason)})
			soft[id] = true
		}
	}
	if result != nil {
		for _, probe := range probes.Probes {
			if probe.Soft == nil {
				continue
			}
			if result.soft[probe.ID] == "ready" {
				checks = append(checks, packCheck{probe.Soft.Check, "ready", probe.Soft.Ready})
			} else {
				checks = append(checks, packCheck{probe.Soft.Check, "blocked", probe.Soft.Blocked})
			}
			soft[probe.Soft.Check] = true
		}
	}
	status := "ready"
	for _, c := range checks {
		if c.status != "blocked" {
			continue
		}
		if !soft[c.id] {
			status = "blocked"
			break
		}
		status = "degraded"
	}
	return packDoctorResult(packID, status, checks), nil
}

func (a *API) packQueryDoctor(ctx context.Context, orgID string, bundle *packs.Bundle, supplied, prior *jsObj) (packCheck, error) {
	inputs, err := resolvePackInputs(bundle, supplied)
	if err != nil {
		return packCheck{}, err
	}
	secretValues, err := a.resolvePackSecrets(bundle, &jsObj{vals: map[string]any{}})
	if err != nil {
		return packCheck{}, err
	}
	runtime, err := a.packRuntime(ctx, orgID, bundle, &jsObj{vals: map[string]any{}}, prior)
	if err != nil {
		return packCheck{}, err
	}
	bindings := map[string]string{}
	for k, v := range runtime.vals["bindings"].(*jsObj).vals {
		bindings[k], _ = v.(string)
	}
	plainInputs, _ := plainJSON(inputs).(map[string]any)
	if err := declarativePackChecks(bundle, plainInputs, secretValues, bindings); err != nil {
		return packCheck{}, err
	}
	source, ok := runtime.vals["source"].(*jsObj)
	if !ok {
		return packCheck{"configuration", "ready", "Pack configuration passed. No data connection is required."}, nil
	}
	_, bound, err := bindPackQueries(bundle, bindings)
	if err != nil {
		return packCheck{}, err
	}
	if err := a.packReadPreflight(ctx, bundle, bound, jsValueString(source.vals["graphqlUrl"]), orgID, plainInputs); err != nil {
		return packCheck{}, err
	}
	return packCheck{"queries", "ready", "Pack queries and response mappings passed."}, nil
}

func (a *API) packGraphjinCheck(ctx context.Context, endpoint, orgID string, probes *packs.Probes) (string, error) {
	token, err := a.mintGraphjinToken(graphjinClaims{orgID: orgID, userID: "pack-doctor", role: "admin"}, 60*time.Second)
	if err != nil {
		return "", err
	}
	if err := a.checkLegacyPackOAuth(ctx, orgID, endpoint); err != nil {
		return "", err
	}
	data, err := watcherGraphQL(ctx, endpoint, http.Header{"Content-Type": {"application/json"}, "Authorization": {"Bearer " + token}},
		`query { gj_config(id: "current") { catalog_revision } }`, &jsObj{vals: map[string]any{}})
	if err != nil {
		return "", err
	}
	config := jsGet(data, "gj_config")
	if rows := jsArray(config); len(rows) > 0 {
		config = rows[0]
	}
	revision := jsGet(config, "catalog_revision")
	if !packTruthy(revision) {
		return "", errors.New("catalog revision unavailable")
	}
	if err := a.runPackCanaries(ctx, probes, endpoint, orgID); err != nil {
		return "", err
	}
	return jsValueString(revision), nil
}

func nullishOr(v, fallback any) any {
	if _, undef := v.(jsUndefined); undef || v == nil {
		return fallback
	}
	return v
}

func joinInts(values []int64) string {
	parts := make([]string, len(values))
	for i, v := range values {
		parts[i] = fmt.Sprint(v)
	}
	return strings.Join(parts, ", ")
}
