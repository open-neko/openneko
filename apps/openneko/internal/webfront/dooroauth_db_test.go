package webfront

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const oauthTestVerifier = "a-verifier-that-is-long-enough-for-the-pkce-rule-0123"

func oauthTestChallenge() string {
	sum := sha256.Sum256([]byte(oauthTestVerifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func formCall(f http.Handler, target string, form url.Values) *httptest.ResponseRecorder {
	return call(f, "POST", target, form.Encode(), map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
}

func jsonHeader(header map[string]string) map[string]string {
	header["Content-Type"] = "application/json"
	return header
}

func approveClient(t *testing.T, f http.Handler, query url.Values) string {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"approve": true, "query": query.Encode()})
	w := call(f, "POST", "/api/v1/my/oauth/authorize", string(body), jsonHeader(sessionCookie("member")))
	if w.Code != 200 {
		t.Fatalf("approve: %d %s", w.Code, w.Body)
	}
	back, err := url.Parse(decode(t, w)["redirect"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if back.Query().Get("state") != query.Get("state") || back.Query().Get("iss") != "https://neko.example" {
		t.Fatalf("answer %s", back)
	}
	return back.Query().Get("code")
}

func TestDoorOAuth(t *testing.T) {
	f, db := signedInChatFront(t)
	const base = "https://neko.example"
	toolsList := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	doorHeader := func(token string) map[string]string {
		return map[string]string{"Authorization": "Bearer " + token, "Content-Type": "application/json", "Accept": "application/json, text/event-stream"}
	}

	t.Run("a refused request names the sign-in data", func(t *testing.T) {
		w := call(f, "POST", doorPath, toolsList, nil)
		want := `Bearer resource_metadata="` + base + `/.well-known/oauth-protected-resource/api/v1/mcp"`
		if w.Code != http.StatusUnauthorized || w.Header().Get("WWW-Authenticate") != want {
			t.Fatalf("%d %q", w.Code, w.Header().Get("WWW-Authenticate"))
		}
		for _, path := range []string{oauthResourceMetaPath, oauthResourceMetaPath + doorPath} {
			meta := decode(t, call(f, "GET", path, "", nil))
			if meta["resource"] != base+doorPath || meta["authorization_servers"].([]any)[0] != base {
				t.Fatalf("%s: %v", path, meta)
			}
		}
		meta := decode(t, call(f, "GET", oauthServerMetaPath, "", nil))
		if meta["issuer"] != base || meta["authorization_endpoint"] != base+"/authorize" || meta["token_endpoint"] != base+oauthTokenPath ||
			meta["registration_endpoint"] != base+oauthRegisterPath || meta["client_id_metadata_document_supported"] != true ||
			meta["code_challenge_methods_supported"].([]any)[0] != "S256" || meta["token_endpoint_auth_methods_supported"].([]any)[0] != "none" {
			t.Fatalf("%v", meta)
		}
	})

	var clientID string
	t.Run("a client registers", func(t *testing.T) {
		for _, bad := range []string{`{}`, `{"redirect_uris":["http://other.example/cb"]}`, `{"redirect_uris":["javascript:alert(1)"]}`} {
			if w := call(f, "POST", oauthRegisterPath, bad, jsonHeader(map[string]string{})); w.Code != http.StatusBadRequest {
				t.Fatalf("%s: %d %s", bad, w.Code, w.Body)
			}
		}
		w := call(f, "POST", oauthRegisterPath, `{"client_name":"Claude","redirect_uris":["https://claude.ai/api/mcp/auth_callback","http://localhost/callback"]}`, jsonHeader(map[string]string{}))
		body := decode(t, w)
		clientID, _ = body["client_id"].(string)
		if w.Code != http.StatusCreated || !strings.HasPrefix(clientID, "onk_client_") || body["token_endpoint_auth_method"] != "none" {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	})

	query := func(redirect string) url.Values {
		return url.Values{"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirect}, "state": {"s1"},
			"code_challenge": {oauthTestChallenge()}, "code_challenge_method": {"S256"}, "resource": {base + doorPath}}
	}
	const claudeBack = "https://claude.ai/api/mcp/auth_callback"

	t.Run("the consent page gets the client and refuses a bad request", func(t *testing.T) {
		w := call(f, "GET", "/api/v1/my/oauth/authorize?"+query(claudeBack).Encode(), "", sessionCookie("member"))
		if body := decode(t, w); w.Code != 200 || body["clientName"] != "Claude" || body["redirectHost"] != "claude.ai" || body["local"] != false {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		w = call(f, "GET", "/api/v1/my/oauth/authorize?"+query("http://localhost:41873/callback").Encode(), "", sessionCookie("member"))
		if body := decode(t, w); w.Code != 200 || body["local"] != true {
			t.Fatalf("local port: %d %s", w.Code, w.Body)
		}
		for name, change := range map[string]func(url.Values){
			"another address":   func(q url.Values) { q.Set("redirect_uri", "https://evil.example/cb") },
			"another path":      func(q url.Values) { q.Set("redirect_uri", "http://localhost:41873/other") },
			"no challenge":      func(q url.Values) { q.Del("code_challenge") },
			"plain challenge":   func(q url.Values) { q.Set("code_challenge_method", "plain") },
			"another server":    func(q url.Values) { q.Set("resource", "https://other.example/mcp") },
			"an unknown client": func(q url.Values) { q.Set("client_id", "onk_client_none") },
		} {
			q := query(claudeBack)
			change(q)
			if w := call(f, "GET", "/api/v1/my/oauth/authorize?"+q.Encode(), "", sessionCookie("member")); w.Code != http.StatusBadRequest {
				t.Fatalf("%s: %d %s", name, w.Code, w.Body)
			}
		}
		if w := call(f, "GET", "/api/v1/my/oauth/authorize?"+query(claudeBack).Encode(), "", nil); w.Code != http.StatusFound && w.Code != http.StatusUnauthorized {
			t.Fatalf("no session: %d", w.Code)
		}
	})

	t.Run("a page of another site cannot approve", func(t *testing.T) {
		body, _ := json.Marshal(map[string]any{"approve": true, "query": query(claudeBack).Encode()})
		header := sessionCookie("member")
		header["Origin"] = "https://other.example"
		header["Sec-Fetch-Site"] = "cross-site"
		header["Content-Type"] = "text/plain"
		if w := call(f, "POST", "/api/v1/my/oauth/authorize", string(body), header); w.Code != http.StatusForbidden {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	})

	t.Run("a denied client gets an error and no code", func(t *testing.T) {
		body, _ := json.Marshal(map[string]any{"approve": false, "query": query(claudeBack).Encode()})
		w := call(f, "POST", "/api/v1/my/oauth/authorize", string(body), jsonHeader(sessionCookie("member")))
		back, _ := url.Parse(decode(t, w)["redirect"].(string))
		if back.Host != "claude.ai" || back.Query().Get("error") != "access_denied" || back.Query().Get("code") != "" {
			t.Fatalf("%s", back)
		}
	})

	tokenForm := func(code string) url.Values {
		return url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {clientID},
			"redirect_uri": {claudeBack}, "code_verifier": {oauthTestVerifier}}
	}

	t.Run("a wrong proof spends the code", func(t *testing.T) {
		code := approveClient(t, f, query(claudeBack))
		form := tokenForm(code)
		form.Set("code_verifier", strings.Repeat("x", 43))
		if w := formCall(f, oauthTokenPath, form); w.Code != http.StatusBadRequest || decode(t, w)["error"] != "invalid_grant" {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		if w := formCall(f, oauthTokenPath, tokenForm(code)); w.Code != http.StatusBadRequest {
			t.Fatalf("second use: %d %s", w.Code, w.Body)
		}
	})

	var access, refresh string
	t.Run("a code gives tokens that open the door", func(t *testing.T) {
		code := approveClient(t, f, query(claudeBack))
		w := formCall(f, oauthTokenPath, tokenForm(code))
		body := decode(t, w)
		access, _ = body["access_token"].(string)
		refresh, _ = body["refresh_token"].(string)
		if w.Code != 200 || !strings.HasPrefix(access, oauthAccessPrefix) || refresh == "" || body["token_type"] != "Bearer" || body["expires_in"] != float64(3600) {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		if w := formCall(f, oauthTokenPath, tokenForm(code)); w.Code != http.StatusBadRequest {
			t.Fatalf("second use: %d %s", w.Code, w.Body)
		}
		if w := call(f, "POST", doorPath, toolsList, doorHeader(access)); w.Code != 200 || !strings.Contains(w.Body.String(), `"name":"delegate_task"`) {
			t.Fatalf("door: %d %s", w.Code, w.Body)
		}
		if row := rowText(t, db, `select kind || ':' || user_id || ':' || name from app_device where oauth_client_id = $1`, clientID); row != "door:member:Claude" {
			t.Fatalf("row %q", row)
		}
		if w := call(f, "GET", "/api/v1/my/vault", "", doorHeader(access)); w.Code != http.StatusForbidden {
			t.Fatalf("vault: %d %s", w.Code, w.Body)
		}
		w = call(f, "POST", doorPath, toolsList, doorHeader(oauthAccessPrefix+strings.Repeat("a", 43)))
		if w.Code != http.StatusUnauthorized || !strings.HasPrefix(w.Header().Get("WWW-Authenticate"), `Bearer error="invalid_token", resource_metadata=`) {
			t.Fatalf("unknown token: %d %q", w.Code, w.Header().Get("WWW-Authenticate"))
		}
	})

	t.Run("an access token stops at its end time", func(t *testing.T) {
		seed(t, db, `update oauth_token set expires_at = now() - interval '1 second' where digest = $1`, sha256Hex(access))
		if w := call(f, "POST", doorPath, toolsList, doorHeader(access)); w.Code != http.StatusUnauthorized {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	})

	t.Run("a refresh gives new tokens and stops the old refresh token", func(t *testing.T) {
		form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {clientID}}
		w := formCall(f, oauthTokenPath, form)
		body := decode(t, w)
		next, _ := body["refresh_token"].(string)
		access, _ = body["access_token"].(string)
		if w.Code != 200 || next == "" || next == refresh {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		if w := call(f, "POST", doorPath, toolsList, doorHeader(access)); w.Code != 200 {
			t.Fatalf("door: %d %s", w.Code, w.Body)
		}
		if w := formCall(f, oauthTokenPath, form); w.Code != http.StatusBadRequest || decode(t, w)["error"] != "invalid_grant" {
			t.Fatalf("old refresh token: %d %s", w.Code, w.Body)
		}
		if w := call(f, "POST", doorPath, toolsList, doorHeader(access)); w.Code != 200 {
			t.Fatalf("a fast second use must keep the client: %d", w.Code)
		}
		seed(t, db, `update oauth_token set used_at = now() - interval '5 minutes' where digest = $1`, sha256Hex(refresh))
		if w := formCall(f, oauthTokenPath, form); w.Code != http.StatusBadRequest {
			t.Fatalf("late second use: %d %s", w.Code, w.Body)
		}
		if w := call(f, "POST", doorPath, toolsList, doorHeader(access)); w.Code != http.StatusUnauthorized {
			t.Fatalf("a late second use must remove the client: %d", w.Code)
		}
		form.Set("refresh_token", next)
		if w := formCall(f, oauthTokenPath, form); w.Code != http.StatusBadRequest {
			t.Fatalf("refresh of a removed client: %d %s", w.Code, w.Body)
		}
	})

	t.Run("the person removes a client on the You page", func(t *testing.T) {
		code := approveClient(t, f, query(claudeBack))
		body := decode(t, formCall(f, oauthTokenPath, tokenForm(code)))
		token := body["access_token"].(string)
		id := rowText(t, db, `select id::text from app_device where oauth_client_id = $1 and revoked_at is null`, clientID)
		list := call(f, "GET", "/api/v1/my/door-tokens", "", sessionCookie("member"))
		if !strings.Contains(list.Body.String(), id) {
			t.Fatalf("list %s", list.Body)
		}
		if w := call(f, "DELETE", "/api/v1/my/door-tokens/"+id, "", sessionCookie("member")); w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		if w := call(f, "POST", doorPath, toolsList, doorHeader(token)); w.Code != http.StatusUnauthorized {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {body["refresh_token"].(string)}}
		if w := formCall(f, oauthTokenPath, form); w.Code != http.StatusBadRequest {
			t.Fatalf("refresh: %d %s", w.Code, w.Body)
		}
	})

	t.Run("a client with a metadata document needs no registration", func(t *testing.T) {
		var docURL string
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id := docURL
			if r.URL.Path == "/wrong" {
				id = "https://other.example/client"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"client_id": id, "client_name": "Claude Code",
				"redirect_uris": []string{"http://localhost/callback", "http://127.0.0.1/callback"}})
		}))
		t.Cleanup(srv.Close)
		docURL = srv.URL + "/client"
		keep := oauthClientDocClient
		oauthClientDocClient = srv.Client
		t.Cleanup(func() { oauthClientDocClient = keep })

		q := query("http://127.0.0.1:5123/callback")
		q.Set("client_id", srv.URL+"/wrong")
		if w := call(f, "GET", "/api/v1/my/oauth/authorize?"+q.Encode(), "", sessionCookie("member")); w.Code != http.StatusBadRequest {
			t.Fatalf("a document for another client: %d %s", w.Code, w.Body)
		}
		q.Set("client_id", docURL)
		if w := call(f, "GET", "/api/v1/my/oauth/authorize?"+q.Encode(), "", sessionCookie("member")); w.Code != 200 || decode(t, w)["clientName"] != "Claude Code" {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		code := approveClient(t, f, q)
		form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {docURL},
			"redirect_uri": {"http://127.0.0.1:5123/callback"}, "code_verifier": {oauthTestVerifier}}
		w := formCall(f, oauthTokenPath, form)
		if w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		if w := call(f, "POST", doorPath, toolsList, doorHeader(decode(t, w)["access_token"].(string))); w.Code != 200 {
			t.Fatalf("door: %d %s", w.Code, w.Body)
		}
	})

	t.Run("a document on a private address is refused", func(t *testing.T) {
		q := query("http://localhost/callback")
		q.Set("client_id", "https://127.0.0.1:9/client")
		if w := call(f, "GET", "/api/v1/my/oauth/authorize?"+q.Encode(), "", sessionCookie("member")); w.Code != http.StatusBadRequest {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	})

	if n := rowText(t, db, `select count(*)::text from oauth_code`); n != "0" {
		t.Fatalf("%s codes left", n)
	}
}
