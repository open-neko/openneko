package webfront

import (
	"context"
	"log"
)

// actionSystems maps each action kind that an installed pack declares to the
// display name of that pack.
func (a *API) actionSystems(ctx context.Context, orgID string, kinds []string) map[string]string {
	out := map[string]string{}
	if len(kinds) == 0 {
		return out
	}
	rows, err := a.DB.Query(ctx, `
		select distinct on (p.target_ref) p.target_ref, i.pack_id
		  from pack_artifact p join pack_install i on i.id = p.pack_install_id
		 where p.org_id = $1 and p.artifact_kind = 'action' and p.target_ref = any($2) and i.status = 'installed'
		 order by p.target_ref, i.created_at desc`, orgID, kinds)
	if err != nil {
		log.Printf("[actions] pack names: %v", err)
		return out
	}
	packOf := map[string]string{}
	for rows.Next() {
		var kind, packID string
		if rows.Scan(&kind, &packID) == nil {
			packOf[kind] = packID
		}
	}
	rows.Close()
	names := map[string]string{}
	for kind, packID := range packOf {
		name, ok := names[packID]
		if !ok {
			if bundle, err := packBundle(orgID, packID, ""); err == nil {
				name = bundle.Manifest.Metadata.Name
			}
			names[packID] = name
		}
		if name != "" {
			out[kind] = name
		}
	}
	return out
}

func systemOf(systems map[string]string, kind string) *string {
	if name, ok := systems[kind]; ok {
		return &name
	}
	return nil
}

func (a *API) withActionSystems(ctx context.Context, orgID string, requests []actionRequestOut) {
	kinds := make([]string, len(requests))
	for i, r := range requests {
		kinds[i] = r.Kind
	}
	systems := a.actionSystems(ctx, orgID, kinds)
	for i := range requests {
		requests[i].System = systemOf(systems, requests[i].Kind)
	}
}
