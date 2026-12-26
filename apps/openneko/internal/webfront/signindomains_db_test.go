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
	seed(t, db, `update organization set signin_allowed_domains = '{}'`)
	enter := func(sub, email string) error {
		_, err := a.upsertUser(ctx, "org", identity{Sub: sub, Email: email})
		return err
	}

	if err := enter("sub-none", "new@elsewhere.test"); !errors.Is(err, errNotAdded) {
		t.Fatalf("with no list, a new person got an account: %v", err)
	}
	if w := call(f, "POST", "/api/v1/admin/signin/provider", `{"provider":"magic-link"}`, admin); w.Code != 400 || !strings.Contains(w.Body.String(), "Add an allowed email domain first") {
		t.Fatalf("sign-in turned on with no domain: %d %s", w.Code, w.Body)
	}
	seed(t, db, `insert into app_user (id, org_id, sub, email, source) values ('usr_before', 'org', 'sub-any', 'pat@elsewhere.test', 'oidc')`)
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

	if w := call(f, "POST", "/api/v1/admin/signin/provider", `{"provider":"magic-link"}`, admin); w.Code != 200 {
		t.Fatalf("sign-in with a domain: %d %s", w.Code, w.Body)
	}
	known := func(email string) bool {
		ok, err := a.provisioned(ctx, email)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if known("guest@partner.test") {
		t.Fatal("email link: an added person at another domain can sign in")
	}
	if w := call(f, "POST", "/api/v1/admin/users", `{"email":"new@partner.test","role":"member"}`, admin); w.Code != 400 || !strings.Contains(w.Body.String(), "not an allowed email domain") {
		t.Fatalf("email link: an admin added a person at another domain: %d %s", w.Code, w.Body)
	}
	if w := call(f, "POST", "/api/v1/admin/users", `{"email":"boss@acme.test","role":"admin"}`, admin); w.Code >= 300 {
		t.Fatalf("email link: add at an allowed domain: %d %s", w.Code, w.Body)
	}
	if !known("boss@acme.test") {
		t.Fatal("email link: an added person at an allowed domain cannot sign in")
	}
	if w := call(f, "POST", "/api/v1/admin/signin/domains", `{"domains":["other.test"]}`, admin); w.Code != 400 || !strings.Contains(w.Body.String(), "no admin could sign in") {
		t.Fatalf("the list dropped the domain of the only admin: %d %s", w.Code, w.Body)
	}
	if w := call(f, "POST", "/api/v1/admin/signin/domains", `{"domains":[]}`, admin); w.Code != 400 || !strings.Contains(w.Body.String(), "needs at least one domain") {
		t.Fatalf("the list was emptied while sign-in is on: %d %s", w.Code, w.Body)
	}
	if w := call(f, "POST", "/api/v1/admin/signin/provider", `{"provider":null}`, admin); w.Code != 200 {
		t.Fatalf("sign-in off: %d %s", w.Code, w.Body)
	}
	if w := call(f, "POST", "/api/v1/admin/signin/domains", `{"domains":[]}`, admin); w.Code != 200 {
		t.Fatalf("clear with sign-in off: %d", w.Code)
	}
}
