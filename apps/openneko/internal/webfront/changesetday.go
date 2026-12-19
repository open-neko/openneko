package webfront

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/open-neko/neko/apps/openneko/internal/packs"
)

// exposureDay is the money that the changes of one pack domain moved in the
// last 24 hours. It leaves out the change that it checks: by request and
// change key before the insert, or by change id after it.
type exposureDay struct {
	orgID, packID, domain string
	requestID, key        string
	changesetID           string
	currency              string
}

type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func (d exposureDay) sum(ctx context.Context, q rowQuerier) (float64, error) {
	var today float64
	err := q.QueryRow(ctx, `
		select coalesce(sum(abs(projected_exposure)), 0)::float8 from action_changeset
		 where org_id = $1 and pack_id = $2 and domain = $3
		   and status in ('previewed', 'pending_approval', 'approved', 'executing', 'applied', 'partially_applied', 'reconcile_required')
		   and created_at >= now() - interval '24 hours'
		   and ($4 = '' or action_request_id is distinct from nullif($4, '')::uuid)
		   and ($5 = '' or idempotency_key <> $5)
		   and ($6 = '' or id::text <> $6)
		   and ($7 = '' or projected_currency is null or projected_currency = $7)`,
		d.orgID, d.packID, d.domain, d.requestID, d.key, d.changesetID, d.currency).Scan(&today)
	return today, err
}

// reserve takes the lock of the domain for the rest of the transaction, so
// that two changes cannot both pass the limit, and refuses a change that
// takes the day above the limit.
func (d exposureDay) reserve(ctx context.Context, tx pgx.Tx, moved, limit float64, packName string) error {
	if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtext($1))`, "changeset-exposure:"+d.orgID+":"+d.packID+":"+d.domain); err != nil {
		return err
	}
	today, err := d.sum(ctx, tx)
	if err != nil {
		return err
	}
	if v := packs.DailyExposureViolation(today, moved, limit, moneyIn(d.currency)); v != "" {
		return errors.New(packName + " caps rejected the change: " + v)
	}
	return nil
}

// moneyIn writes an amount in the currency, or as a plain number when the
// currency is not known.
func moneyIn(currency string) func(float64) string {
	if currency == "" {
		return nil
	}
	return func(n float64) string { return changeMoney(n, currency) }
}

// changesetCurrency is the one currency of the money fields of a change, or
// "" when no money field names one. Amounts in two currencies cannot be
// added, so such a change is refused.
func changesetCurrency(op *changesetOperation, inputs map[string]any, rows []packs.ChangeRow, packName string) (string, error) {
	seen := map[string]bool{}
	for field, u := range op.Units {
		money := u.Unit == "money"
		if u.UnitBy != nil {
			for _, unit := range u.UnitBy.Values {
				money = money || unit == "money"
			}
		}
		if !money {
			continue
		}
		if c, ok := inputs[u.CurrencyInput].(string); ok && strings.TrimSpace(c) != "" {
			seen[strings.ToUpper(strings.TrimSpace(c))] = true
		}
		if u.CurrencyField == "" {
			continue
		}
		for _, row := range rows {
			if len(jsFieldValues(row.AfterImage, field)) == 0 && len(jsFieldValues(row.BeforeImage, field)) == 0 {
				continue
			}
			for _, c := range append(jsFieldValues(row.AfterImage, u.CurrencyField), jsFieldValues(row.BeforeImage, u.CurrencyField)...) {
				if c = strings.ToUpper(strings.TrimSpace(c)); c != "" {
					seen[c] = true
				}
			}
		}
	}
	if len(seen) > 1 {
		return "", fmt.Errorf("This %s change moves money in more than one currency. Make one change for each currency.", packName)
	}
	for c := range seen {
		return c, nil
	}
	return "", nil
}
