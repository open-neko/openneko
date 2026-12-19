package webfront

import (
	"context"
	"strconv"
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

func TestDailyLimitCountsEveryCurrencyAndShowsMoney(t *testing.T) {
	db := testpg.Migrated(t)
	seedOrg(t, db)
	ctx := context.Background()
	const original = "81000000-0000-4000-8000-000000000001"
	seed(t, db, `insert into action_changeset (id, org_id, domain, operation_id, risk_class, idempotency_key, status, cap_snapshot, projected_exposure, projected_currency, pack_id)
		values ($1, 'org', 'catalog', 'product_update', 2, 'eur-1', 'applied', '{}', 50, 'EUR', 'shop')`, original)
	seed(t, db, `insert into action_changeset (org_id, domain, operation_id, risk_class, idempotency_key, status, cap_snapshot, inverse_of_id, pack_id)
		values ('org', 'catalog', 'product_update', 2, 'undo-1', 'applied', '{}', $1, 'shop')`, original)
	eur := exposureDay{orgID: "org", packID: "shop", domain: "catalog", currency: "EUR"}
	reserve := func(moved, limit float64) error {
		return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error { return eur.reserve(ctx, tx, moved, limit, "Shop") })
	}
	if err := reserve(60, 100); err == nil || !strings.Contains(err.Error(), changeMoney(110, "EUR")) || !strings.Contains(err.Error(), changeMoney(100, "EUR")) {
		t.Fatalf("a day in one currency over the limit: %v", err)
	}

	seed(t, db, `insert into action_changeset (org_id, domain, operation_id, risk_class, idempotency_key, status, cap_snapshot, projected_exposure, projected_currency, pack_id) values
		('org', 'catalog', 'product_update', 2, 'usd-1', 'applied', '{}', 60, 'USD', 'shop'),
		('org', 'catalog', 'product_update', 2, 'xyz-1', 'applied', '{}', 40, 'XYZ', 'shop'),
		('org', 'catalog', 'product_update', 2, 'old-1', 'applied', '{}', 10, null, 'shop')`)
	if today, same, err := eur.sum(ctx, db); err != nil || today != 160 || same {
		t.Fatalf("day: %v %v %v; want 160 in every currency, the undo frees nothing", today, same, err)
	}
	if err := reserve(30, 200); err != nil {
		t.Fatalf("190 of 200: %v", err)
	}
	err := reserve(45, 200)
	if err == nil || strings.Contains(err.Error(), "EUR") || strings.Contains(err.Error(), "€") {
		t.Fatalf("a day in several currencies over the limit: %v", err)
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

func TestChangesetCurrencyAcceptsOnlyThreeLetterCodes(t *testing.T) {
	op := &changesetOperation{Units: map[string]changesetUnit{"amount": {Unit: "money", CurrencyField: "currency"}}}
	for _, c := range []string{"EURO", "€", "E1R", "eur1", "US D"} {
		v, err := jsParse([]byte(`{"amount":5,"currency":` + strconv.Quote(c) + `}`))
		if err != nil {
			t.Fatal(err)
		}
		_, err = changesetCurrency(op, nil, []packs.ChangeRow{{BeforeImage: emptyJSObj(), AfterImage: v}}, "Shop")
		if err == nil || !strings.Contains(err.Error(), "three-letter code") {
			t.Errorf("%q: %v", c, err)
		}
	}
	if _, err := changesetCurrency(&changesetOperation{Units: map[string]changesetUnit{"amount": {Unit: "money", CurrencyInput: "shop.currency"}}},
		map[string]any{"shop.currency": "dollars"}, nil, "Shop"); err == nil {
		t.Error("a pack input that is not a currency code passed")
	}
}
