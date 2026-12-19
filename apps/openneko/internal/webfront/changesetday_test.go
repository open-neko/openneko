package webfront

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/open-neko/neko/apps/openneko/internal/testpg"
)

func TestTwoChangesAtOnceCannotBothPassTheDailyLimit(t *testing.T) {
	db := testpg.Migrated(t)
	seedOrg(t, db)
	ctx := context.Background()
	var wg sync.WaitGroup
	results := make([]error, 2)
	for i, key := range []string{"day-a", "day-b"} {
		wg.Go(func() {
			results[i] = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
				day := exposureDay{orgID: "org", packID: "shop", domain: "catalog", key: key}
				if err := day.reserve(ctx, tx, 60, 100, "Shop"); err != nil {
					return err
				}
				time.Sleep(200 * time.Millisecond)
				_, err := tx.Exec(ctx, `insert into action_changeset (org_id, domain, operation_id, risk_class, idempotency_key, status, cap_snapshot, projected_exposure, pack_id)
					values ('org', 'catalog', 'product_update', 2, $1, 'pending_approval', '{}', 60, 'shop')`, key)
				return err
			})
		})
	}
	wg.Wait()
	if (results[0] == nil) == (results[1] == nil) {
		t.Fatalf("want one change to pass and one to be refused: %v", results)
	}

	var pending string
	if err := db.QueryRow(ctx, `select id::text from action_changeset where org_id = 'org' limit 1`).Scan(&pending); err != nil {
		t.Fatal(err)
	}
	seed(t, db, `insert into action_changeset (org_id, domain, operation_id, risk_class, idempotency_key, status, cap_snapshot, projected_exposure, pack_id)
		values ('org', 'catalog', 'product_update', 2, 'day-c', 'applied', '{}', 50, 'shop')`)
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		return exposureDay{orgID: "org", packID: "shop", domain: "catalog", changesetID: pending}.reserve(ctx, tx, 60, 100, "Shop")
	})
	if err == nil {
		t.Fatal("a change that a later applied change pushed over the limit still runs")
	}
}
