package webfront

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/open-neko/neko/apps/openneko/internal/testpg"
)

func TestActionSystemsNameThePack(t *testing.T) {
	t.Setenv("OPENNEKO_PACKS_DIR", filepath.Join("..", "..", "..", "..", "packs"))
	db := testpg.Migrated(t)
	seed(t, db, `insert into organization (id, name) values ('org', 'Org') on conflict do nothing`)
	seed(t, db, `insert into pack_install (id, org_id, pack_id, version, manifest_hash, status)
		values ('90000000-0000-4000-8000-000000000002', 'org', 'magento', '0.4.0', 'h', 'installed')`)
	seed(t, db, `insert into pack_artifact (pack_install_id, org_id, artifact_kind, artifact_key, target_ref, desired_hash, last_applied_hash)
		values ('90000000-0000-4000-8000-000000000002', 'org', 'action', 'action.manage_catalog', 'magento.manage_catalog', 'h', 'h')`)
	a := &API{DB: db}
	got := a.actionSystems(context.Background(), "org", []string{"magento.manage_catalog", "send_webhook"})
	if len(got) != 1 || got["magento.manage_catalog"] != "Magento" {
		t.Errorf("systems %v", got)
	}
	requests := []actionRequestOut{{Kind: "magento.manage_catalog"}, {Kind: "send_webhook"}}
	a.withActionSystems(context.Background(), "org", requests)
	if requests[0].System == nil || *requests[0].System != "Magento" || requests[1].System != nil {
		t.Errorf("requests %+v", requests)
	}
}
