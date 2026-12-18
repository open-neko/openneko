package webfront

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/open-neko/neko/apps/openneko/internal/gjhost"
	"github.com/open-neko/neko/apps/openneko/internal/gjstore"
)

// ManagedAPISource is an API source that OpenNeko adds itself, such as the
// operations API of the demo.
type ManagedAPISource struct {
	Name    string
	Spec    string
	BaseURL string
	// Operations are the operation ids that take writes. Each one is a
	// GraphQL field under its own id.
	Operations []string
	// Roles are the token roles that may call the operations.
	Roles []string
}

// RegisterManagedAPISource adds src to the stored DeepORG configuration
// with the steps of an admin: the OpenAPI document, the source, then the
// writes of each operation. It returns false when the org has the source's
// document already, so an admin who removed the source keeps it removed.
// DeepORG need not run; it loads the new version at its start.
func RegisterManagedAPISource(ctx context.Context, pool *pgxpool.Pool, store *gjstore.Store, orgID, actorName string, src ManagedAPISource) (bool, error) {
	a := &API{DB: pool, GJ: store}
	var active bool
	if err := pool.QueryRow(ctx, `select exists (select 1 from openapi_spec_asset
		where org_id = $1 and source_name = $2 and status = 'active')`, orgID, src.Name).Scan(&active); err != nil {
		return false, err
	}
	if active {
		return false, nil
	}
	doc, version, err := store.Read(ctx)
	if err != nil {
		return false, err
	}
	if version == gjhost.NoStoredConfig {
		return false, errors.New("the DeepORG store holds no configuration yet")
	}
	replace := false
	for _, item := range configObjects(documentSection(doc, "sources")) {
		o, _ := item.(*jsObj)
		if o == nil || !strings.EqualFold(jsStr(o.vals["name"]), src.Name) {
			continue
		}
		if !strings.EqualFold(jsStr(o.vals["kind"]), "api") {
			return false, fmt.Errorf("a %s source named %q exists already", orDefault(jsStr(o.vals["kind"]), "database"), src.Name)
		}
		replace = true
	}
	summary, err := inspectOpenAPISpec(src.Spec, src.Name+".yaml", "", &src.BaseURL)
	if err != nil {
		return false, err
	}
	asset, err := a.storeOpenAPIAsset(ctx, actor{OrgID: orgID}, "upload", src.Name+".yaml", nil, summary)
	if err != nil {
		return false, err
	}
	change := func(payload *jsObj) error {
		var secrets []string
		_, err := a.runSourceConfigChange(ctx, orgID, actorName, payload, &secrets, false)
		return err
	}
	if err := change(jsObjOf("action", "register_source", "kind", "api", "name", src.Name, "specAssetId", asset.ID, "replace", replace)); err != nil {
		return false, fmt.Errorf("register the %s source: %w", src.Name, err)
	}
	file, err := managedOpenAPISpecFilename(orgID, src.Name)
	if err != nil {
		return false, err
	}
	spec := strings.TrimSuffix(file, ".yaml")
	roles := make([]any, len(src.Roles))
	for i, r := range src.Roles {
		roles[i] = r
	}
	for _, op := range src.Operations {
		if err := change(jsObjOf("action", "enable_api_writes", "source", src.Name, "spec", spec, "operation", op,
			"exposeAs", op, "allowedRoles", roles)); err != nil {
			return false, fmt.Errorf("enable %s: %w", op, err)
		}
	}
	if err := a.activateOpenAPIAsset(ctx, orgID, src.Name, asset.ID); err != nil {
		return false, err
	}
	return true, nil
}
