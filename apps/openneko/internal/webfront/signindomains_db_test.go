package webfront

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestSignInAllowedDomains(t *testing.T) {
	f, db := signedInChatFront(t)
	a := f.API
	ctx := context.Background()
	admin := sessionCookie("admin")
	enter := func(sub, email string) error {
		_, err := a.upsertUser(ctx, "org", identity{Sub: sub, Email: email})
		return err
	}

	if err := enter("sub-any", "pat@elsewhere.test"); err != nil {
		t.Fatalf("with no list, a new person did not get an account: %v", err)
	}
	if w := call(f, "POST", "/api/v1/admin/signin/domains", `{"domains":["not a domain"]}`, admin); w.Code != 400 {
		t.Fatalf("a bad domain: %d %s", w.Code, w.Body)
	}
	if w := call(f, "POST", "/api/v1/admin/signin/domains", `{"domains":["acme.test"]}`, sessionCookie("member")); w.Code == 200 {
		t.Fatal("a member set the list")
	}
	w := call(f, "POST", "/api/v1/admin/signin/domains", `{"domains":["@Acme.test ","acme.test","shop.acme.test"]}`, admin)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"allowedDomains":["acme.test","shop.acme.test"]`) {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	if w := call(f, "GET", "/api/v1/admin/signin/status", "", admin); !strings.Contains(w.Body.String(), `"allowedDomains":["acme.test","shop.acme.test"]`) {
		t.Fatalf("status: %s", w.Body)
	}

	if err := enter("sub-out", "sam@other.test"); !errors.Is(err, errNotAdded) {
		t.Fatalf("a new person at another domain: %v", err)
	}
	if err := enter("sub-sub", "sam@evil-acme.test"); !errors.Is(err, errNotAdded) {
		t.Fatalf("a domain that only ends like an allowed one: %v", err)
	}
	if err := enter("sub-in", "Lee@ACME.test"); err != nil {
		t.Fatalf("a new person at an allowed domain: %v", err)
	}
	if err := enter("sub-any", "pat@elsewhere.test"); err != nil {
		t.Fatalf("a person with an account from before the list: %v", err)
	}
	seed(t, db, `insert into app_user (id, org_id, email, source) values ('usr_added', 'org', 'guest@partner.test', 'manual')`)
	if err := enter("sub-guest", "guest@partner.test"); err != nil {
		t.Fatalf("a person whom an admin added, at another domain: %v", err)
	}

	if w := call(f, "POST", "/api/v1/admin/signin/domains", `{"domains":[]}`, admin); w.Code != 200 {
		t.Fatalf("clear: %d", w.Code)
	}
	if err := enter("sub-out", "sam@other.test"); err != nil {
		t.Fatalf("after the list is empty: %v", err)
	}
}
