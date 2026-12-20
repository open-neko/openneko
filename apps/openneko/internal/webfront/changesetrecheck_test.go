package webfront

import (
	"net/http"
	"slices"
	"testing"
)

func TestCheckAgainAppliesAChangeThatTheStoreNowShows(t *testing.T) {
	r := removeRealSpecialPrice(t, true)
	admin := sessionCookie("admin")
	path := "/api/v1/action-requests/" + r.request + "/recheck"
	undo := `{"entity_ref":"MARINA-CRN2001","idempotency_key":"undo-after-check-MARINA-CRN2001"}`
	if got := r.text(`select e.status || '|' || (e.result->>'message') from action_execution e where e.action_request_id = $1::uuid`, r.request); got !=
		"reconcile_required|The store still holds a special price of AED\u00a00.00 for MARINA-CRN2001. Check the product in the store." {
		t.Fatalf("execution: %q", got)
	}
	if _, err := r.create("magento.undo_changeset", undo); err == nil {
		t.Fatal("an undo of a change that needs checking was prepared")
	}

	w := call(r.f, "POST", path, "", admin)
	if w.Code != 200 || w.Body.String() != `{"status":"reconcile_required","message":"The store still holds a special price of AED`+"\u00a0"+`0.00 for MARINA-CRN2001. Check the product in the store."}` {
		t.Fatalf("check while the store holds zero: %d %s", w.Code, w.Body.String())
	}

	r.shop.mu.Lock()
	product := r.shop.products["MARINA-CRN2001"]
	product["custom_attributes"] = slices.DeleteFunc(product["custom_attributes"].([]any), func(o any) bool {
		code := o.(map[string]any)["attribute_code"]
		return code == "special_price" || code == "special_from_date"
	})
	r.shop.mu.Unlock()
	w = call(r.f, "POST", path, "", admin)
	if w.Code != 200 || w.Body.String() != `{"status":"applied","message":"OpenNeko removed the special price of MARINA-CRN2001. To undo this change, ask in chat."}` {
		t.Fatalf("check after the store dropped it: %d %s", w.Code, w.Body.String())
	}
	if got := r.text(`select c.status || '|' || r.status || '|' || coalesce(r.error, '') || '|' || e.status || '|' || (e.result->>'status')
		from action_changeset c join action_changeset_row r on r.changeset_id = c.id join action_execution e on e.changeset_id = c.id where c.id = $1::uuid`, r.changes); got != "applied|applied||succeeded|applied" {
		t.Fatalf("after the check: %s", got)
	}
	undoID, err := r.create("magento.undo_changeset", undo)
	if err != nil {
		t.Fatalf("undo after the check: %v", err)
	}
	if got := r.text(`select payload->>'inverse_of' from action_request where id = $1::uuid`, undoID); got != r.changes {
		t.Fatalf("the undo reverses %s, want %s", got, r.changes)
	}
	if w := call(r.f, "POST", path, "", admin); w.Code != 409 || w.Body.String() != `{"error":"This change does not need a check."}` {
		t.Fatalf("a second check: %d %s", w.Code, w.Body.String())
	}
}

func TestOnlyAnAdministratorChecksAChangeAgain(t *testing.T) {
	f, db := memoryFront(t)
	id := rowText(t, db, `insert into action_request (org_id, scope, kind, payload, status) values ('org', 'external', 'shop.change', '{}', 'executed') returning id::text`)
	for _, c := range []struct {
		path string
		who  map[string]string
		code int
		body string
	}{
		{"/api/v1/action-requests/" + id + "/recheck", sessionCookie("member"), 403, `{"error":"admin only"}`},
		{"/api/v1/action-requests/00000000-0000-4000-8000-000000000000/recheck", sessionCookie("admin"), 404, `{"error":"not found"}`},
		{"/api/v1/action-requests/" + id + "/recheck", sessionCookie("admin"), 409, `{"error":"This change does not need a check."}`},
	} {
		if w := call(f, "POST", c.path, "", c.who); w.Code != c.code || w.Body.String() != c.body {
			t.Errorf("%s: %d %s", c.path, w.Code, w.Body.String())
		}
	}
}

func TestACheckThatLosesARaceChangesNothing(t *testing.T) {
	r := removeRealSpecialPrice(t, true)
	r.shop.mu.Lock()
	product := r.shop.products["MARINA-CRN2001"]
	product["custom_attributes"] = slices.DeleteFunc(product["custom_attributes"].([]any), func(o any) bool {
		code := o.(map[string]any)["attribute_code"]
		return code == "special_price" || code == "special_from_date"
	})
	r.shop.onGet = func() {
		r.text(`with c as (update action_changeset set status = 'approved' where id = $1::uuid returning 1),
			w as (update action_changeset_row set status = 'draft' where changeset_id = $1::uuid returning 1) select (select count(*) from c) + (select count(*) from w)`, r.changes)
	}
	r.shop.mu.Unlock()
	w := call(r.f, "POST", "/api/v1/action-requests/"+r.request+"/recheck", "", sessionCookie("admin"))
	if w.Code != 409 || w.Body.String() != `{"error":"This change does not need a check."}` {
		t.Fatalf("a check that lost the race: %d %s", w.Code, w.Body.String())
	}
	if got := r.text(`select c.status || '|' || string_agg(r.status, ',') from action_changeset c join action_changeset_row r on r.changeset_id = c.id where c.id = $1::uuid group by c.status`, r.changes); got != "approved|draft" {
		t.Fatalf("after the lost race: %s", got)
	}
}

func TestACheckThatCannotReadTheStoreAnswersAPlainSentence(t *testing.T) {
	r := removeRealSpecialPrice(t, true)
	r.shop.mu.Lock()
	r.shop.onGet = func() { panic(http.ErrAbortHandler) }
	r.shop.mu.Unlock()
	w := call(r.f, "POST", "/api/v1/action-requests/"+r.request+"/recheck", "", sessionCookie("admin"))
	if w.Code != 502 || w.Body.String() != `{"error":"OpenNeko could not check this change now. Try again in a few minutes."}` {
		t.Fatalf("a check that cannot read the store: %d %s", w.Code, w.Body.String())
	}
}
