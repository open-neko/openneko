package webfront

import (
	"net/http"
	"strings"
	"testing"
)

func TestVaultSite(t *testing.T) {
	for in, want := range map[string]string{
		"https://www.Supplier.example/login?x=1": "supplier.example",
		"portal.supplier.example":                "portal.supplier.example",
		"  ":                                     "",
		"not a host":                             "",
	} {
		if got := vaultSite(in); got != want {
			t.Errorf("vaultSite(%q) = %q, want %q", in, got, want)
		}
	}
	if !vaultSiteCovers("supplier.example", "portal.supplier.example") || !vaultSiteCovers("supplier.example", "www.supplier.example") {
		t.Error("a subdomain of the site gets the login")
	}
	if vaultSiteCovers("supplier.example", "supplier.example.evil.test") || vaultSiteCovers("supplier.example", "notsupplier.example") {
		t.Error("another host got the login")
	}
}

func TestVault(t *testing.T) {
	f, db := signedInChatFront(t)
	member, admin := sessionCookie("member"), sessionCookie("admin")

	res := call(f, http.MethodPost, "/api/v1/my/vault", `{"site":"https://www.supplier.example/login","login":"amy@shop.example","password":"s3cret-Pass"}`, member)
	if res.Code != http.StatusOK {
		t.Fatalf("save: %d %s", res.Code, res.Body)
	}
	if strings.Contains(res.Body.String(), "s3cret-Pass") {
		t.Fatalf("the save answer shows the password: %s", res.Body)
	}
	id := decode(t, res)["item"].(map[string]any)["id"].(string)

	if got := rowText(t, db, `select site || '|' || login || '|' || (secret like 'enc:v1:%')::text from user_vault_item where id = $1`, id); got != "supplier.example|amy@shop.example|true" {
		t.Fatalf("stored row: %s", got)
	}

	res = call(f, http.MethodGet, "/api/v1/my/vault", "", member)
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "supplier.example") || strings.Contains(res.Body.String(), "s3cret") ||
		strings.Contains(res.Body.String(), "enc:v1") {
		t.Fatalf("list: %d %s", res.Code, res.Body)
	}
	if res := call(f, http.MethodGet, "/api/v1/my/vault", "", admin); strings.Contains(res.Body.String(), "supplier.example") {
		t.Fatalf("an admin sees the login of another person: %s", res.Body)
	}
	if res := call(f, http.MethodDelete, "/api/v1/my/vault/"+id, "", admin); res.Code != http.StatusNotFound {
		t.Fatalf("an admin removed the login of another person: %d", res.Code)
	}

	res = call(f, http.MethodPost, "/api/v1/my/vault", `{"site":"supplier.example","login":"AMY@shop.example","password":"new-Pass"}`, member)
	if res.Code != http.StatusOK || rowText(t, db, `select count(*)::text from user_vault_item`) != "1" {
		t.Fatalf("a second save for one login: %d %s", res.Code, res.Body)
	}

	before := rowText(t, db, `select secret from user_vault_item where id = $1`, id)
	res = call(f, http.MethodPatch, "/api/v1/my/vault/"+id, `{"login":"amy.b@shop.example"}`, member)
	if res.Code != http.StatusOK || strings.Contains(res.Body.String(), "enc:v1") ||
		rowText(t, db, `select login || '|' || (secret = $2)::text from user_vault_item where id = $1`, id, before) != "amy.b@shop.example|true" {
		t.Fatalf("a new login name: %d %s", res.Code, res.Body)
	}
	res = call(f, http.MethodPatch, "/api/v1/my/vault/"+id, `{"password":"third-Pass"}`, member)
	if res.Code != http.StatusOK || strings.Contains(res.Body.String(), "third-Pass") ||
		rowText(t, db, `select (secret <> $2 and secret like 'enc:v1:%')::text from user_vault_item where id = $1`, id, before) != "true" {
		t.Fatalf("a new password: %d %s", res.Code, res.Body)
	}
	if res := call(f, http.MethodPatch, "/api/v1/my/vault/"+id, `{"login":"AMY@shop.example","password":"new-Pass"}`, member); res.Code != http.StatusOK {
		t.Fatalf("a new login name and password: %d %s", res.Code, res.Body)
	}
	if res := call(f, http.MethodPatch, "/api/v1/my/vault/"+id, `{}`, member); res.Code != http.StatusBadRequest {
		t.Fatalf("an empty change: %d", res.Code)
	}
	if res := call(f, http.MethodPatch, "/api/v1/my/vault/"+id, `{"login":"x"}`, admin); res.Code != http.StatusNotFound {
		t.Fatalf("an admin changed the login of another person: %d", res.Code)
	}
	if _, _, secret, err := f.API.vaultSecret(t.Context(), "org", "member", id); err != nil || secret != "new-Pass" {
		t.Fatalf("the server reads the password: %q %v", secret, err)
	}

	if res := call(f, http.MethodPost, "/api/v1/my/vault", `{"site":"","login":"a","password":"b"}`, member); res.Code != http.StatusBadRequest {
		t.Fatalf("a save with no site: %d", res.Code)
	}
	if res := call(f, http.MethodDelete, "/api/v1/my/vault/"+id, "", member); res.Code != http.StatusOK {
		t.Fatalf("remove: %d %s", res.Code, res.Body)
	}
	if rowText(t, db, `select count(*)::text from user_vault_item`) != "0" {
		t.Fatal("the login stayed after the remove")
	}
}
