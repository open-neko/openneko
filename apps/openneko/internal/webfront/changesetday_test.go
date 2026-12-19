package webfront

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/open-neko/neko/apps/openneko/internal/packs"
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

func TestDailyLimitAddsOneCurrencyAndShowsMoney(t *testing.T) {
	db := testpg.Migrated(t)
	seedOrg(t, db)
	ctx := context.Background()
	const original = "81000000-0000-4000-8000-000000000001"
	seed(t, db, `insert into action_changeset (id, org_id, domain, operation_id, risk_class, idempotency_key, status, cap_snapshot, projected_exposure, projected_currency, pack_id)
		values ($1, 'org', 'catalog', 'product_update', 2, 'eur-1', 'applied', '{}', 50, 'EUR', 'shop')`, original)
	seed(t, db, `insert into action_changeset (org_id, domain, operation_id, risk_class, idempotency_key, status, cap_snapshot, projected_exposure, projected_currency, pack_id) values
		('org', 'catalog', 'product_update', 2, 'usd-1', 'applied', '{}', 60, 'USD', 'shop'),
		('org', 'catalog', 'product_update', 2, 'old-1', 'applied', '{}', 10, null, 'shop')`)
	seed(t, db, `insert into action_changeset (org_id, domain, operation_id, risk_class, idempotency_key, status, cap_snapshot, inverse_of_id, pack_id)
		values ('org', 'catalog', 'product_update', 2, 'undo-1', 'applied', '{}', $1, 'shop')`, original)
	eur := exposureDay{orgID: "org", packID: "shop", domain: "catalog", currency: "EUR"}
	if today, err := eur.sum(ctx, db); err != nil || today != 60 {
		t.Fatalf("EUR day: %v %v; want 60: 50 EUR and 10 with no currency, the undo frees nothing", today, err)
	}
	reserve := func(moved float64) error {
		return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error { return eur.reserve(ctx, tx, moved, 100, "Shop") })
	}
	if err := reserve(30); err != nil {
		t.Fatalf("90 EUR of 100: %v", err)
	}
	err := reserve(45)
	if err == nil || !strings.Contains(err.Error(), changeMoney(105, "EUR")) || !strings.Contains(err.Error(), changeMoney(100, "EUR")) {
		t.Fatalf("over the limit: %v", err)
	}
}

func TestChangesetCurrencyRefusesTwoCurrencies(t *testing.T) {
	op := &changesetOperation{Units: map[string]changesetUnit{"amount": {Unit: "money", CurrencyField: "currency"}}}
	row := func(raw string) packs.ChangeRow {
		v, err := jsParse([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		return packs.ChangeRow{BeforeImage: emptyJSObj(), AfterImage: v}
	}
	if c, err := changesetCurrency(op, nil, []packs.ChangeRow{row(`{"amount":5,"currency":"eur"}`)}, "Shop"); err != nil || c != "EUR" {
		t.Fatalf("one currency: %q %v", c, err)
	}
	if _, err := changesetCurrency(op, nil, []packs.ChangeRow{row(`{"amount":5,"currency":"EUR"}`), row(`{"amount":5,"currency":"USD"}`)}, "Shop"); err == nil {
		t.Fatal("a change in two currencies passed")
	}
}
