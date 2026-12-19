package webfront

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/open-neko/neko/apps/openneko/internal/packs"
)

// packCapsFromInputs gives each declared cap the value of its input, or its
// default.
func packCapsFromInputs(controls *packs.Controls, inputs map[string]any) map[string]any {
	caps := map[string]any{}
	for _, cap := range controls.Caps {
		caps[cap.Key] = cap.Default
		if cap.Input != "" {
			caps[cap.Key] = jsNumberValue(inputs[cap.Input])
		}
	}
	return caps
}

func (p *packApplyRun) writePackControls(ctx context.Context, tx pgx.Tx, controls *packs.Controls, inputs map[string]any) error {
	caps, scopes := packCapsFromInputs(controls, inputs), any([]any{})
	if p.probes != nil && p.probes.outputs["scopes"] != nil {
		scopes = p.probes.outputs["scopes"]
	}
	scope := packJSON(map[string]any{"stores": scopes})
	for _, control := range controls.Domains {
		enabled := control.DomainEnabled(inputs)
		if _, err := tx.Exec(ctx, `insert into pack_domain_control (org_id, pack_id, domain, risk_class, enabled, auto_execute, caps, scope)
			values ($1, $7, $2, $3, $4, false, $5::jsonb, $6::jsonb)
			on conflict (org_id, pack_id, domain) do update set enabled = excluded.enabled, caps = excluded.caps, scope = excluded.scope, updated_at = now()`,
			p.orgID, control.Domain, control.RiskClass, enabled, packJSON(caps), scope, p.packID); err != nil {
			return err
		}
	}
	for _, c := range controls.Classifications {
		if _, err := tx.Exec(ctx, `insert into pack_attribute_classification (org_id, pack_id, domain, entity_type, attribute, risk_class, category,
			rationale, reviewed, pack_default)
			values ($1, $8, $2, $3, $4, $5, $6, $7, true, true)
			on conflict (org_id, pack_id, domain, entity_type, attribute) do update set risk_class = excluded.risk_class, category = excluded.category,
			rationale = excluded.rationale, reviewed = true, pack_default = true, updated_at = now()`,
			p.orgID, c.Domain, c.EntityType, c.Attribute, c.RiskClass, c.Category, c.Rationale, p.packID); err != nil {
			return err
		}
	}
	return nil
}

// packRuntimeValue resolves a declared runtime value. A map with "$probe"
// takes a probe output and a map with "$input" takes a pack input; each falls
// back to its "default". Any other value stays as written.
func packRuntimeValue(value any, inputs map[string]any, probes *packProbeResult) any {
	switch t := value.(type) {
	case map[string]any:
		if name, ok := t["$probe"].(string); ok {
			if probes != nil && probes.outputs[name] != nil {
				return probes.outputs[name]
			}
			return t["default"]
		}
		if key, ok := t["$input"].(string); ok {
			return packString(nullishOr(inputs[key], t["default"]))
		}
		out := make(map[string]any, len(t))
		for k, v := range t {
			out[k] = packRuntimeValue(v, inputs, probes)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, v := range t {
			out[i] = packRuntimeValue(v, inputs, probes)
		}
		return out
	}
	return value
}
