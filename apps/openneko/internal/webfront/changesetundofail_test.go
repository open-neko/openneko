package webfront

import (
	"context"
	"errors"
	"testing"

	"github.com/open-neko/neko/apps/openneko/internal/testpg"
)

func TestFailedUndoFreesTheChange(t *testing.T) {
	db := testpg.Migrated(t)
	seedOrg(t, db)
	a := &API{Gate: &Gate{}, DB: db}
	const (
		request  = "aaaaaaaa-0000-4000-8000-0000000000f1"
		original = "80000000-0000-4000-8000-0000000000f1"
		undo     = "80000000-0000-4000-8000-0000000000f2"
	)
	seed(t, db, `insert into action_request (id, org_id, scope, kind, status, payload) values ($1, 'org', 'external', 'shop.undo', 'approved', '{}')`, request)
	seed(t, db, `insert into action_changeset (id, org_id, domain, operation_id, risk_class, idempotency_key, status)
		values ($1, 'org', 'catalog', 'op', 1, 'k1', 'applied')`, original)
	seed(t, db, `insert into action_changeset (id, org_id, action_request_id, inverse_of_id, domain, operation_id, risk_class, idempotency_key, status)
		values ($1, 'org', $2, $3, 'catalog', 'op', 1, 'k2', 'approved')`, undo, request, original)
	failing := func(context.Context, *actionRequestRecord) (*actionExecutionOutcome, error) {
		return nil, errors.New("the shop is down")
	}
	if err := a.executeActionRequest(context.Background(), "org", request, failing); err != nil {
		t.Fatal(err)
	}
	if got := rowText(t, db, `select r.status || '|' || c.status from action_request r join action_changeset c on c.action_request_id = r.id where r.id = $1`, request); got != "failed|cancelled" {
		t.Fatalf("after a failed undo: %s", got)
	}
}
