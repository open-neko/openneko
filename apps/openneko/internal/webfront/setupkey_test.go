package webfront

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/open-neko/neko/apps/openneko/internal/secrets"
	"github.com/open-neko/neko/apps/openneko/internal/testpg"
)

const testSetupKey = "kx7Qp2mV9sLw4Rt8Yb3Nc6Hd1Fg5Jz0Ae"

func setupKeyFront(t *testing.T, status string, exposed bool) *Front {
	t.Helper()
	db := testpg.Migrated(t)
	seedOrg(t, db)
	g := newGate(t)
	seedSignInSecrets(t, g.SecretsDir, status)
	g.DB, g.Exposed, g.SetupKey = db, exposed, testSetupKey
	return &Front{
		App:  fstest.MapFS{"index.html": {Data: []byte("app")}},
		Gate: g,
		API:  &API{Gate: g, DB: db, Version: "7.0.0", SecretsDir: g.SecretsDir},
	}
}

func enterSetupKey(f *Front, key, peer string) *httptest.ResponseRecorder {
	form := url.Values{"key": {key}, "returnTo": {"/admin/settings"}}
	r := httptest.NewRequest("POST", setupKeyAPI, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.RemoteAddr = peer + ":1234"
	w := httptest.NewRecorder()
	f.ServeHTTP(w, r)
	return w
}

func TestReachableInstallWithoutSignInNeedsTheSetupKey(t *testing.T) {
	f := setupKeyFront(t, `{"provider":null}`, true)

	if w := call(f, "GET", "/admin/settings", "", nil); w.Code != http.StatusFound || !strings.HasPrefix(w.Header().Get("Location"), SetupKeyPage+"?returnTo=") {
		t.Fatalf("page with no key: %d %q", w.Code, w.Header().Get("Location"))
	}
	for _, p := range []string{"/api/v1/auth/session", "/api/v1/admin/signin/status", "/api/v1/sso/setup/status", "/api/v1/integrations/connect/x/start", "/api/v1/pack-accounts/p/k", "/api/v1/mcp"} {
		if w := call(f, "GET", p, "", nil); w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "setup key") {
			t.Errorf("%s with no key: %d %s", p, w.Code, w.Body.String())
		}
	}
	if w := call(f, "GET", SetupKeyPage, "", nil); w.Code != http.StatusOK {
		t.Fatalf("setup key page: %d", w.Code)
	}

	w := enterSetupKey(f, "wrong-"+testSetupKey, "192.0.2.1")
	if w.Code != http.StatusSeeOther || !strings.Contains(w.Header().Get("Location"), "error=wrong&") || len(w.Result().Cookies()) != 0 {
		t.Fatalf("wrong key: %d %q %v", w.Code, w.Header().Get("Location"), w.Result().Cookies())
	}
	w = enterSetupKey(f, testSetupKey, "192.0.2.3")
	cookies := w.Result().Cookies()
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/admin/settings" || len(cookies) != 1 {
		t.Fatalf("right key: %d %q %v", w.Code, w.Header().Get("Location"), cookies)
	}
	c := cookies[0]
	if c.Name != SetupCookie || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || strings.Contains(c.Value, testSetupKey) {
		t.Fatalf("cookie %+v", c)
	}
	withKey := map[string]string{"Cookie": SetupCookie + "=" + c.Value}
	if w := call(f, "GET", "/api/v1/auth/session", "", withKey); w.Code != http.StatusOK {
		t.Fatalf("with the setup cookie: %d %s", w.Code, w.Body.String())
	}
	if w := call(f, "GET", "/api/v1/auth/session", "", map[string]string{"Cookie": SetupCookie + "=" + c.Value + "x"}); w.Code != http.StatusUnauthorized {
		t.Fatalf("with a forged cookie: %d", w.Code)
	}
	if w := call(f, "POST", "/api/v1/settings/finish", "", withKey); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "sign-in") {
		t.Fatalf("finish with sign-in off: %d %s", w.Code, w.Body.String())
	}

	var events []string
	rows, err := f.API.DB.Query(t.Context(), `select event from audit_chain order by seq`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var e string
		_ = rows.Scan(&e)
		events = append(events, e)
	}
	if strings.Count(strings.Join(events, " "), "setup_key.used") != 1 || !strings.Contains(strings.Join(events, " "), "setup_key.refused") {
		t.Fatalf("audit %v", events)
	}

	seedSignInSecrets(t, f.Gate.SecretsDir, liveScalekit)
	seed(t, f.API.DB, `update app_user set last_login_at = now() where id = 'admin'`)
	f.Gate.Reset()
	if w := call(f, "GET", "/admin/settings", "", withKey); w.Code != http.StatusFound || !strings.HasPrefix(w.Header().Get("Location"), "/signin?") {
		t.Fatalf("setup cookie once sign-in is on: %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := enterSetupKey(f, testSetupKey, "192.0.2.4"); len(w.Result().Cookies()) != 0 {
		t.Fatalf("the setup key still gives a cookie once sign-in is on")
	}
}

func TestLoopbackInstallWithoutSignInNeedsNoSetupKey(t *testing.T) {
	f := setupKeyFront(t, `{"provider":null}`, false)
	if w := call(f, "GET", "/api/v1/auth/session", "", nil); w.Code != http.StatusOK {
		t.Fatalf("loopback install: %d %s", w.Code, w.Body.String())
	}
}

func TestReachableURL(t *testing.T) {
	for raw, want := range map[string]bool{
		"":                                     false,
		"  ":                                   false,
		"http://localhost:3000":                false,
		"http://127.0.0.1:3000/":               false,
		"http://[::1]:3000":                    false,
		"https://openneko.example.com":         true,
		"openneko.example.com":                 true,
		"localhost:3000":                       false,
		"127.0.0.1:3000":                       false,
		"openneko.example.com:443":             true,
		"ftp://openneko.example.com":           true,
		"https://user:pw@openneko.example.com": true,
		"https://openneko.example.com/?a=1":    true,
		"http://":                              true,
	} {
		if got := ReachableURL(raw); got != want {
			t.Errorf("%q: got %v, want %v", raw, got, want)
		}
	}
}

func TestCheckSetupKey(t *testing.T) {
	off, on, unread := AuthStatus{}, AuthStatus{Provider: []byte(`{"pluginName":"scalekit"}`)}, AuthStatus{Unknown: true}
	for _, c := range []struct {
		reachable, shared bool
		status            AuthStatus
		key, uses         string
		refused, notSaid  string
	}{
		{reachable: false, status: off},
		{reachable: true, status: on},
		{reachable: true, status: on, key: "q7v9"},
		{reachable: true, status: on, key: testSetupKey, uses: testSetupKey},
		{reachable: true, status: off, refused: "other computers can reach", notSaid: "shared store"},
		{reachable: true, status: unread, refused: "cannot read its saved settings"},
		{reachable: true, status: off, key: "q7v9", refused: "too short"},
		{reachable: false, status: off, key: "q7v9", refused: "too short"},
		{reachable: true, status: off, key: testSetupKey, uses: testSetupKey},
		{shared: true, status: off, refused: "keeps its settings in a shared store", notSaid: "other computers"},
		{shared: true, status: unread, refused: "keeps its settings in a shared store", notSaid: "other computers"},
		{shared: true, status: on},
		{shared: true, status: off, key: testSetupKey, uses: testSetupKey},
		{reachable: true, shared: true, status: off, refused: "other computers can reach"},
	} {
		uses, err := CheckSetupKey(c.reachable, c.shared, c.status, c.key)
		if c.refused == "" && (err != nil || uses != c.uses) {
			t.Errorf("%+v: %q %v", c, uses, err)
		}
		if c.refused != "" && (err == nil || !strings.Contains(err.Error(), c.refused)) {
			t.Errorf("%+v: %v", c, err)
		}
		if c.notSaid != "" && err != nil && strings.Contains(err.Error(), c.notSaid) {
			t.Errorf("%+v: %v", c, err)
		}
		if err != nil && c.key != "" && strings.Contains(err.Error(), c.key) {
			t.Errorf("%+v: the message holds the key", c)
		}
	}
}

func TestSetupKeyPagesNameNoSetting(t *testing.T) {
	f := setupKeyFront(t, `{"provider":null}`, true)
	f.Gate.SetupKey = ""
	for _, p := range []string{"/api/v1/auth/session", "/api/v1/admin/signin/status"} {
		if w := call(f, "GET", p, "", nil); w.Code != http.StatusUnauthorized || strings.Contains(w.Body.String(), SetupKeyEnv) || strings.Contains(w.Body.String(), "cloud console") {
			t.Errorf("%s: %d %s", p, w.Code, w.Body.String())
		}
	}
}

func callFrom(f http.Handler, method, target, peer, host string, header map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, nil)
	r.RemoteAddr, r.Host = peer, host
	for k, v := range header {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	f.ServeHTTP(w, r)
	return w
}

func TestLoopbackInstallJudgesEachRequest(t *testing.T) {
	f := setupKeyFront(t, `{"provider":null}`, false)
	f.Gate.CheckRequests = true
	for _, c := range []struct {
		name, peer, host string
		header           map[string]string
		local            bool
	}{
		{name: "localhost", peer: "127.0.0.1:50000", host: "localhost:3000", local: true},
		{name: "loopback address", peer: "127.0.0.1:50000", host: "127.0.0.1:3000", local: true},
		{name: "IPv6 loopback", peer: "[::1]:50000", host: "[::1]:3000", local: true},
		{name: "a .localhost name", peer: "127.0.0.1:50000", host: "app.localhost", local: true},
		{name: "the local socket", peer: "@", host: "localhost", local: true},
		{name: "another computer", peer: "192.0.2.1:50000", host: "localhost:3000"},
		{name: "a name that points here", peer: "127.0.0.1:50000", host: "rebind.example.com:3000"},
		{name: "no host", peer: "127.0.0.1:50000", host: ""},
		{name: "a proxy", peer: "127.0.0.1:50000", host: "localhost:3000", header: map[string]string{"X-Forwarded-For": "203.0.113.5"}},
		{name: "a standard proxy", peer: "127.0.0.1:50000", host: "localhost:3000", header: map[string]string{"Forwarded": "for=203.0.113.5"}},
		{name: "a proxy host", peer: "127.0.0.1:50000", host: "localhost:3000", header: map[string]string{"X-Forwarded-Host": "openneko.example.com"}},
		{name: "a proxy scheme", peer: "127.0.0.1:50000", host: "localhost:3000", header: map[string]string{"X-Forwarded-Proto": "https"}},
		{name: "a real address", peer: "127.0.0.1:50000", host: "localhost:3000", header: map[string]string{"X-Real-IP": "203.0.113.5"}},
		{name: "a proxy chain", peer: "127.0.0.1:50000", host: "localhost:3000", header: map[string]string{"Via": "1.1 proxy"}},
		{name: "a CDN", peer: "127.0.0.1:50000", host: "localhost:3000", header: map[string]string{"CF-Connecting-IP": "203.0.113.5"}},
		{name: "another CDN", peer: "127.0.0.1:50000", host: "localhost:3000", header: map[string]string{"True-Client-IP": "203.0.113.5"}},
		{name: "a client address", peer: "127.0.0.1:50000", host: "localhost:3000", header: map[string]string{"X-Client-IP": "203.0.113.5"}},
		{name: "a proxy server", peer: "127.0.0.1:50000", host: "localhost:3000", header: map[string]string{"X-Forwarded-Server": "edge"}},
		{name: "a hosting edge", peer: "127.0.0.1:50000", host: "localhost:3000", header: map[string]string{"Fly-Client-IP": "203.0.113.5"}},
		{name: "a page of this app", peer: "127.0.0.1:50000", host: "localhost:3000", header: map[string]string{"Origin": "http://localhost:3000", "Sec-Fetch-Site": "same-origin"}, local: true},
		{name: "the dev server", peer: "127.0.0.1:50000", host: "localhost:5173", header: map[string]string{"Origin": "http://localhost:5173", "Sec-Fetch-Site": "same-origin"}, local: true},
		{name: "a page on a loopback address", peer: "[::1]:50000", host: "[::1]:3000", header: map[string]string{"Origin": "http://[::1]:3000"}, local: true},
		{name: "a GET with a null origin", peer: "127.0.0.1:50000", host: "localhost:3000", header: map[string]string{"Origin": "null"}, local: true},
		{name: "a page of another site", peer: "127.0.0.1:50000", host: "localhost:3000", header: map[string]string{"Origin": "https://evil.example"}},
		{name: "a cross-site request", peer: "127.0.0.1:50000", host: "localhost:3000", header: map[string]string{"Sec-Fetch-Site": "cross-site"}},
		{name: "a page on another local port", peer: "127.0.0.1:50000", host: "localhost:3000", header: map[string]string{"Origin": "http://localhost:5173", "Sec-Fetch-Site": "same-site"}},
		{name: "another local port with no fetch mark", peer: "127.0.0.1:50000", host: "localhost:3000", header: map[string]string{"Origin": "http://localhost:5173"}},
		{name: "a same-site request with no origin", peer: "127.0.0.1:50000", host: "localhost:3000", header: map[string]string{"Sec-Fetch-Site": "same-site", "Sec-Fetch-Mode": "cors"}},
		{name: "another loopback name", peer: "127.0.0.1:50000", host: "localhost:3000", header: map[string]string{"Origin": "http://127.0.0.1:3000"}},
		{name: "another scheme", peer: "127.0.0.1:50000", host: "localhost:3000", header: map[string]string{"Origin": "https://localhost:3000"}},
		{name: "an origin with a path", peer: "127.0.0.1:50000", host: "localhost:3000", header: map[string]string{"Origin": "http://localhost:3000/x"}},
		{name: "the default port", peer: "127.0.0.1:50000", host: "localhost", header: map[string]string{"Origin": "http://LocalHost:80"}, local: true},
		{name: "a typed address", peer: "127.0.0.1:50000", host: "127.0.0.1:3000", header: map[string]string{"Sec-Fetch-Site": "none", "Sec-Fetch-Mode": "navigate"}, local: true},
		{name: "a link from another site", peer: "127.0.0.1:50000", host: "localhost:3000", header: map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "navigate"}, local: true},
		{name: "a link from another local port", peer: "[::1]:50000", host: "[::1]:3000", header: map[string]string{"Sec-Fetch-Site": "same-site", "Sec-Fetch-Mode": "navigate"}, local: true},
	} {
		w := callFrom(f, "GET", "/api/v1/auth/session", c.peer, c.host, c.header)
		if c.local && w.Code != http.StatusOK {
			t.Errorf("%s: %d %s", c.name, w.Code, w.Body.String())
		}
		if !c.local && (w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "openneko setup-key")) {
			t.Errorf("%s: %d %s", c.name, w.Code, w.Body.String())
		}
	}
	for name, header := range map[string]map[string]string{
		"a null origin":                {"Origin": "null"},
		"another site":                 {"Origin": "https://evil.example"},
		"a cross-site form":            {"Sec-Fetch-Site": "cross-site"},
		"another local port":           {"Origin": "http://localhost:5173", "Sec-Fetch-Site": "same-site"},
		"a form of another local port": {"Origin": "http://127.0.0.1:8080", "Sec-Fetch-Site": "same-site", "Sec-Fetch-Mode": "navigate"},
		"a same-site form":             {"Sec-Fetch-Site": "same-site", "Sec-Fetch-Mode": "navigate"},
	} {
		if w := callFrom(f, "POST", "/api/v1/settings/finish", "127.0.0.1:50000", "localhost:3000", header); w.Code != http.StatusUnauthorized {
			t.Errorf("a change from %s: %d %s", name, w.Code, w.Body.String())
		}
	}
	for _, host := range []string{"localhost:3000", "127.0.0.1:3000", "[::1]:3000"} {
		own := map[string]string{"Origin": "http://" + host, "Sec-Fetch-Site": "same-origin", "Sec-Fetch-Mode": "cors"}
		if w := callFrom(f, "POST", "/api/v1/settings/finish", "127.0.0.1:50000", host, own); w.Code == http.StatusUnauthorized {
			t.Errorf("a change from this app at %s: %d %s", host, w.Code, w.Body.String())
		}
	}
	page := callFrom(f, "GET", "/admin/settings", "192.0.2.1:50000", "openneko.example.com", nil)
	if page.Code != http.StatusFound || !strings.HasPrefix(page.Header().Get("Location"), SetupKeyPage) {
		t.Fatalf("a page for another computer: %d %q", page.Code, page.Header().Get("Location"))
	}
	for _, p := range setupOpenPaths {
		method := "GET"
		if p == setupKeyAPI {
			method = "POST"
		}
		if w := callFrom(f, method, p, "192.0.2.1:50000", "openneko.example.com", nil); w.Code == http.StatusUnauthorized || w.Code == http.StatusForbidden || w.Code == http.StatusNotFound {
			t.Errorf("%s for another computer: %d", p, w.Code)
		}
	}

	f.Gate.PeerUnknown = true
	if w := callFrom(f, "GET", "/api/v1/auth/session", "172.17.0.1:50000", "localhost:3000", nil); w.Code != http.StatusOK {
		t.Fatalf("Docker on loopback: %d %s", w.Code, w.Body.String())
	}
	if w := callFrom(f, "GET", "/api/v1/auth/session", "172.17.0.1:50000", "rebind.example.com", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("Docker on loopback with another host: %d", w.Code)
	}
}

func TestLocalSetupKeyIsMadeOnce(t *testing.T) {
	dir := t.TempDir()
	first, err := LocalSetupKey(dir)
	if err != nil || len(first) < 48 {
		t.Fatalf("the first key: %d %v", len(first), err)
	}
	again, err := LocalSetupKey(dir)
	if err != nil || again != first {
		t.Fatalf("a second call made another key: %v", err)
	}
	info, err := os.Stat(secrets.Path(dir))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the secret store: %v %v", info, err)
	}
	raw, err := os.ReadFile(secrets.Path(dir))
	if err != nil || strings.Contains(string(raw), first) {
		t.Fatalf("the store holds the key as plain text: %v", err)
	}
}

func TestLoopbackInstallLetsAKeyHolderIn(t *testing.T) {
	f := setupKeyFront(t, `{"provider":null}`, false)
	f.Gate.CheckRequests = true
	if w := callFrom(f, "GET", "/admin/settings", "192.0.2.1:50000", "openneko.example.com", nil); w.Code != http.StatusFound || !strings.HasPrefix(w.Header().Get("Location"), SetupKeyPage) {
		t.Fatalf("another computer with a key set: %d %q", w.Code, w.Header().Get("Location"))
	}
	w := enterSetupKey(f, testSetupKey, "192.0.2.1")
	if len(w.Result().Cookies()) != 1 {
		t.Fatalf("the setup key: %q", w.Header().Get("Location"))
	}
	withKey := map[string]string{"Cookie": SetupCookie + "=" + w.Result().Cookies()[0].Value}
	if w := callFrom(f, "GET", "/api/v1/auth/session", "192.0.2.1:50000", "openneko.example.com", withKey); w.Code != http.StatusOK {
		t.Fatalf("another computer with the setup cookie: %d %s", w.Code, w.Body.String())
	}
	if w := callFrom(f, "POST", "/api/v1/settings/finish", "192.0.2.1:50000", "openneko.example.com", withKey); w.Code != http.StatusConflict {
		t.Fatalf("finish from another computer with sign-in off: %d %s", w.Code, w.Body.String())
	}
	local := httptest.NewRequest("POST", setupKeyAPI, strings.NewReader(url.Values{"key": {testSetupKey}, "returnTo": {"/admin/settings"}}.Encode()))
	local.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	local.RemoteAddr, local.Host = "127.0.0.1:50000", "localhost:3000"
	lw := httptest.NewRecorder()
	f.ServeHTTP(lw, local)
	if lw.Code != http.StatusSeeOther || lw.Header().Get("Location") != "/admin/settings" {
		t.Fatalf("the setup key from this computer: %d %q", lw.Code, lw.Header().Get("Location"))
	}
}

func TestSavedPublicURLMakesNoRequestLocal(t *testing.T) {
	f := setupKeyFront(t, `{"provider":null}`, false)
	f.Gate.CheckRequests = true
	local := func(header map[string]string) *httptest.ResponseRecorder {
		return callFrom(f, "GET", "/api/v1/auth/session", "127.0.0.1:50000", "127.0.0.1:3000", header)
	}
	save := func(u string) {
		seed(t, f.API.DB, `insert into llm_provider_config (org_id, scope, provider, config) values ('org', 'public-url', 'public-url', jsonb_build_object('url', $1::text))
			on conflict (org_id, scope) do update set config = excluded.config`, u)
		f.Gate.Reset()
	}
	for _, u := range []string{"https://openneko.example.com", "openneko.example.com"} {
		save(u)
		if w := local(nil); w.Code != http.StatusUnauthorized {
			t.Fatalf("a proxy that looks local with %q saved: %d %s", u, w.Code, w.Body.String())
		}
		door := callFrom(f, "POST", "/api/v1/mcp", "127.0.0.1:50000", "localhost:3000", map[string]string{"Content-Type": "application/json"})
		var refusal map[string]string
		if err := json.Unmarshal(door.Body.Bytes(), &refusal); err != nil || door.Code != http.StatusUnauthorized || refusal["code"] != SetupKeyNeeded || refusal["error"] == "" {
			t.Fatalf("the MCP command with %q saved: %d %s", u, door.Code, door.Body.String())
		}
		if w := callFrom(f, "GET", "/api/v1/version", "127.0.0.1:50000", "127.0.0.1:3000", nil); w.Code != http.StatusOK {
			t.Fatalf("an open route with %q saved: %d", u, w.Code)
		}
	}
	w := enterSetupKey(f, testSetupKey, "127.0.0.1")
	if len(w.Result().Cookies()) != 1 {
		t.Fatalf("the setup key with a saved public URL: %q", w.Header().Get("Location"))
	}
	if w := local(map[string]string{"Cookie": SetupCookie + "=" + w.Result().Cookies()[0].Value}); w.Code != http.StatusOK {
		t.Fatalf("the setup cookie with a saved public URL: %d", w.Code)
	}
	save("http://localhost:3000")
	if w := local(nil); w.Code != http.StatusOK {
		t.Fatalf("a local public URL: %d %s", w.Code, w.Body.String())
	}
}

func TestZeroGateStaysOpenWithoutSignIn(t *testing.T) {
	f := setupKeyFront(t, `{"provider":null}`, false)
	f.Gate.SetupKey = ""
	if w := callFrom(f, "GET", "/api/v1/auth/session", "192.0.2.1:50000", "openneko.example.com", map[string]string{"X-Forwarded-For": "203.0.113.5"}); w.Code != http.StatusOK {
		t.Fatalf("the demo on loopback: %d %s", w.Code, w.Body.String())
	}
}

func TestWrongSetupKeysNeverLockOutTheOwner(t *testing.T) {
	f := setupKeyFront(t, `{"provider":null}`, true)
	for i := range 60 {
		form := url.Values{"key": {"wrong"}}
		r := httptest.NewRequest("POST", setupKeyAPI, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("X-Forwarded-For", "198.51.100."+strconv.Itoa(i))
		r.RemoteAddr = "192.0.2.9:1234"
		f.ServeHTTP(httptest.NewRecorder(), r)
	}
	if _, ok := f.Gate.setupFails.peers["192.0.2.9"]; len(f.Gate.setupFails.peers) != 1 || !ok {
		t.Fatalf("wrong keys counted by a header that the client sets: %v", f.Gate.setupFails.peers)
	}
	if w := enterSetupKey(f, testSetupKey, "192.0.2.9"); len(w.Result().Cookies()) != 1 {
		t.Fatalf("the right key after many wrong keys: %q", w.Header().Get("Location"))
	}

	f.Gate.WrongKeyDelay = 50 * time.Millisecond
	start := time.Now()
	enterSetupKey(f, "wrong", "192.0.2.10")
	if time.Since(start) < f.Gate.WrongKeyDelay {
		t.Fatal("a wrong key costs no delay")
	}
}

func TestWrongSetupKeysKeepABoundedList(t *testing.T) {
	var f setupFails
	now := time.Now()
	for i := range setupFailPeers + 10 {
		f.add("198.51.100."+strconv.Itoa(i), now)
	}
	if len(f.peers) != setupFailPeers || f.order.Len() != setupFailPeers {
		t.Fatalf("addresses kept: %d %d", len(f.peers), f.order.Len())
	}
	if _, ok := f.peers["198.51.100.0"]; ok {
		t.Fatal("the oldest address stays")
	}
	if _, ok := f.peers["198.51.100."+strconv.Itoa(setupFailPeers+9)]; !ok {
		t.Fatal("the newest address is gone")
	}
	f.add("192.0.2.50", now.Add(setupFailWindow+time.Minute))
	if len(f.peers) != 1 {
		t.Fatalf("old addresses after the window: %d", len(f.peers))
	}
}

func TestWrongSetupKeysWaitOnlyUpToTheLimit(t *testing.T) {
	var f setupFails
	f.waiters.Store(setupWaitersMax)
	start := time.Now()
	f.wait(t.Context(), time.Minute)
	if time.Since(start) > 5*time.Second || f.waiters.Load() != setupWaitersMax {
		t.Fatalf("a try above the limit waited: %v %d", time.Since(start), f.waiters.Load())
	}
	f.waiters.Store(0)
	start = time.Now()
	f.wait(t.Context(), 30*time.Millisecond)
	if time.Since(start) < 30*time.Millisecond || f.waiters.Load() != 0 {
		t.Fatalf("a try below the limit: %v %d", time.Since(start), f.waiters.Load())
	}
}

func TestSetupKeyWorksUntilAnAdministratorSignsIn(t *testing.T) {
	f := setupKeyFront(t, liveScalekit, true)
	if w := call(f, "GET", "/api/v1/admin/signin/status", "", nil); w.Code == http.StatusOK {
		t.Fatalf("no key and no session: %d", w.Code)
	}
	w := enterSetupKey(f, testSetupKey, "192.0.2.1")
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("the setup key while no administrator signed in: %q", w.Header().Get("Location"))
	}
	withKey := map[string]string{"Cookie": SetupCookie + "=" + cookies[0].Value}
	if w := call(f, "GET", "/api/v1/admin/signin/status", "", withKey); w.Code != http.StatusOK {
		t.Fatalf("the setup cookie while no administrator signed in: %d %s", w.Code, w.Body.String())
	}
	if status := decode(t, call(f, "GET", "/api/v1/admin/signin/status", "", withKey)); status["setupKeyOpen"] != true {
		t.Fatalf("the notice while the setup key works: %v", status)
	}
	member := sessionCookie("member")
	member["Cookie"] += "; " + SetupCookie + "=" + cookies[0].Value
	if w := call(f, "GET", "/api/v1/admin/signin/status", "", member); w.Code != http.StatusForbidden {
		t.Fatalf("a member session with the setup cookie: %d", w.Code)
	}

	seed(t, f.API.DB, `update app_user set last_login_at = now() where id = 'admin'`)
	f.Gate.Reset()
	if w := call(f, "GET", "/api/v1/admin/signin/status", "", withKey); w.Code == http.StatusOK {
		t.Fatalf("the setup cookie after an administrator signed in: %d", w.Code)
	}
	if status := decode(t, call(f, "GET", "/api/v1/admin/signin/status", "", sessionCookie("admin"))); status["setupKeyOpen"] != false {
		t.Fatalf("the notice after an administrator signed in: %v", status)
	}
	if w := enterSetupKey(f, testSetupKey, "192.0.2.1"); len(w.Result().Cookies()) != 0 || w.Header().Get("Location") != "/signin?error=signin-on" {
		t.Fatalf("the setup key after an administrator signed in: %q", w.Header().Get("Location"))
	}
}

func TestRefusedSetupKeysWriteOneAuditRowForEachWindow(t *testing.T) {
	f := setupKeyFront(t, `{"provider":null}`, true)
	now := time.Now()
	f.Gate.Now = func() time.Time { return now }
	wrong := func(n int) {
		for range n {
			form := url.Values{"key": {"wrong"}}
			r := httptest.NewRequest("POST", setupKeyAPI, strings.NewReader(form.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("X-Forwarded-For", "203.0.113.7")
			r.RemoteAddr = "192.0.2.20:1234"
			f.ServeHTTP(httptest.NewRecorder(), r)
		}
	}
	rows := func() []string {
		var out []string
		r, err := f.API.DB.Query(t.Context(), `select payload::text from audit_chain where event = 'setup_key.refused' order by seq`)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		for r.Next() {
			var p string
			_ = r.Scan(&p)
			out = append(out, p)
		}
		return out
	}
	wrong(20)
	if got := rows(); len(got) != 1 || !strings.Contains(got[0], `"192.0.2.20"`) || strings.Contains(got[0], "203.0.113.7") {
		t.Fatalf("20 wrong keys in one window: %v", got)
	}
	now = now.Add(setupFailWindow + time.Minute)
	wrong(1)
	if got := rows(); len(got) != 2 || !strings.Contains(got[1], `"wrongKeys": 20`) && !strings.Contains(got[1], `"wrongKeys":20`) {
		t.Fatalf("the next window: %v", got)
	}
}

func TestSetupKeyReturnsOnlyToThisSite(t *testing.T) {
	for raw, want := range map[string]string{
		"/admin/settings?tab=1": "/admin/settings?tab=1",
		"/\t/evil.com":          "/",
		"/\r\n/evil.com":        "/",
		"/\\evil.com":           "/",
		"\\\\evil.com":          "/",
		"//evil.com":            "/",
		"https://evil.com/":     "/",
		"evil.com":              "/",
		SetupKeyPage + "?x=1":   "/",
	} {
		if got := localReturnPath(raw); got != want {
			t.Errorf("%q: got %q, want %q", raw, got, want)
		}
	}
}

func TestSetupCookieEndsWhenSignInTurnsOn(t *testing.T) {
	f := setupKeyFront(t, `{"provider":null}`, true)
	w := enterSetupKey(f, testSetupKey, "192.0.2.1")
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("the setup key: %q", w.Header().Get("Location"))
	}
	withKey := map[string]string{"Cookie": SetupCookie + "=" + cookies[0].Value}
	if w := call(f, "GET", "/api/v1/auth/session", "", withKey); w.Code != http.StatusOK {
		t.Fatalf("the setup cookie: %d", w.Code)
	}
	if err := f.API.selectSignInProvider(scalekitPlugin); err != nil {
		t.Fatal(err)
	}
	if err := f.API.selectSignInProvider(""); err != nil {
		t.Fatal(err)
	}
	if w := call(f, "GET", "/api/v1/auth/session", "", withKey); w.Code != http.StatusUnauthorized {
		t.Fatalf("the setup cookie after sign-in went on and off: %d", w.Code)
	}
}

func TestSetupCookieEndsWhenSignInStopsForAnyReason(t *testing.T) {
	f := setupKeyFront(t, liveScalekit, true)
	w := enterSetupKey(f, testSetupKey, "192.0.2.1")
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("the setup key while sign-in is live: %q", w.Header().Get("Location"))
	}
	withKey := map[string]string{"Cookie": SetupCookie + "=" + cookies[0].Value}
	if w := call(f, "GET", "/api/v1/admin/signin/status", "", withKey); w.Code != http.StatusOK {
		t.Fatalf("the setup cookie: %d", w.Code)
	}
	before := f.Gate.Status(t.Context()).SignInStamp
	if err := secrets.Change(f.Gate.SecretsDir, func(s secrets.Store) (secrets.Store, error) {
		next, _ := secrets.Unset(s, signInProviderSection(scalekitPlugin), "SCALEKIT_CLIENT_SECRET")
		return next, nil
	}); err != nil {
		t.Fatal(err)
	}
	f.Gate.Reset()
	status := f.Gate.Status(t.Context())
	if status.Live() || status.SignInStamp == "" || status.SignInStamp == before {
		t.Fatalf("sign-in that stopped: live %v, stamp %q, before %q", status.Live(), status.SignInStamp, before)
	}
	if w := call(f, "GET", "/api/v1/auth/session", "", withKey); w.Code != http.StatusUnauthorized {
		t.Fatalf("the setup cookie after sign-in stopped: %d", w.Code)
	}
	f.Gate.Reset()
	if again := f.Gate.Status(t.Context()).SignInStamp; again != status.SignInStamp {
		t.Fatalf("a second answer stamps again: %q %q", again, status.SignInStamp)
	}
}

func TestSetupCookieEndsWhenTheSignInChangeCannotBeSaved(t *testing.T) {
	f := setupKeyFront(t, liveScalekit, true)
	w := enterSetupKey(f, testSetupKey, "192.0.2.1")
	if len(w.Result().Cookies()) != 1 {
		t.Fatalf("the setup key while sign-in is live: %q", w.Header().Get("Location"))
	}
	withKey := map[string]string{"Cookie": SetupCookie + "=" + w.Result().Cookies()[0].Value}
	before := f.Gate.Status(t.Context()).SignInStamp
	if err := secrets.Change(f.Gate.SecretsDir, func(s secrets.Store) (secrets.Store, error) {
		next, _ := secrets.Unset(s, signInProviderSection(scalekitPlugin), "SCALEKIT_CLIENT_SECRET")
		return next, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(f.Gate.SecretsDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(f.Gate.SecretsDir, 0o700) })
	f.Gate.Reset()
	status := f.Gate.Status(t.Context())
	if status.Live() || status.SignInStamp == before {
		t.Fatalf("an unsaved change keeps the stamp: live %v, stamp %q", status.Live(), status.SignInStamp)
	}
	if w := call(f, "GET", "/api/v1/auth/session", "", withKey); w.Code != http.StatusUnauthorized {
		t.Fatalf("the setup cookie after an unsaved change: %d", w.Code)
	}
	if err := os.Chmod(f.Gate.SecretsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	f.Gate.Reset()
	if again := f.Gate.Status(t.Context()).SignInStamp; again != status.SignInStamp {
		t.Fatalf("a second answer changes the stamp: %q %q", again, status.SignInStamp)
	}
	store, err := secrets.Read(f.Gate.SecretsDir)
	if err != nil || store[signInSectionName][signInLiveKey] != "on" {
		t.Fatalf("a second answer wrote the change again: %v", err)
	}
	fresh := enterSetupKey(f, testSetupKey, "192.0.2.1")
	if len(fresh.Result().Cookies()) != 1 {
		t.Fatalf("a new setup key entry: %q", fresh.Header().Get("Location"))
	}
	if w := call(f, "GET", "/api/v1/auth/session", "", map[string]string{"Cookie": SetupCookie + "=" + fresh.Result().Cookies()[0].Value}); w.Code != http.StatusOK {
		t.Fatalf("a new setup cookie: %d", w.Code)
	}
}

func TestPersonFreeRoutes(t *testing.T) {
	for target, want := range map[string]bool{
		"/api/v1/hooks/wf-1":                          true,
		"/api/v1/hooks/wf-1/result/run-1":             true,
		"/api/v1/hooks/packs/shop":                    true,
		"/api/v1/channels/telegram/inbound":           true,
		"/api/channels/slack/inbound":                 true,
		"/api/v1/workflows/wf-1/runs":                 true,
		"/api/v1/workflows/wf-1/runs/run-1/artifact":  true,
		"/api/v1/integrations/connect/x/callback":     true,
		"/api/v1/pack-accounts/p/k/callback":          true,
		"/api/v1/auth/callback":                       true,
		"/api/v1/auth/status":                         true,
		oauthRegisterPath:                             true,
		oauthTokenPath:                                true,
		"/.well-known/oauth-authorization-server":     true,
		"/api/v1/auth/session":                        false,
		"/api/v1/auth/device/approve":                 false,
		"/api/v1/sso/setup/status":                    false,
		"/api/v1/integrations/connect/x/start":        false,
		"/api/v1/pack-accounts/p/k":                   false,
		"/api/v1/pack-accounts/p/k/start":             false,
		"/api/v1/workflows/wf-1/manual-runs":          false,
		"/api/v1/channels/telegram":                   false,
		"/api/v1/mcp":                                 false,
		"/signin":                                     false,
		"/api/v1/pack-accounts/p/k%2Fcallback":        false,
		"/api/v1/pack-accounts/p%2Fk/callback":        false,
		"/api/v1/channels/a%2Fb/inbound":              true,
		"/api/v1/hooks/wf-1/":                         false,
		"/api/v1/workflows/wf-1/runs/a%2Fb":           true,
		"/api/v1/integrations/connect/a%2Fb/callback": true,
		"/api/v1/integrations/connect/x%2Fy/start":    false,
	} {
		if got := personFreeRoute(httptest.NewRequest("GET", target, nil)); got != want {
			t.Errorf("%s: got %v", target, got)
		}
	}
	for _, routes := range []map[string]bool{personFreePaths, personFreeTemplates} {
		for route := range routes {
			if GoRoutes[route] == nil {
				t.Errorf("%s checks its own caller but is no route", route)
			}
		}
	}
	for _, route := range []string{oauthRegisterPath, oauthTokenPath} {
		if GoRoutes[route] == nil || !personFreePaths[route] {
			t.Errorf("%s: a route %v, checks its own caller %v", route, GoRoutes[route] != nil, personFreePaths[route])
		}
	}
	door := httptest.NewRequest("POST", "/api/v1/mcp", nil)
	door.Header.Set("Authorization", "Bearer onk_pak_0123456789ab_"+strings.Repeat("x", 43))
	if !personFreeRoute(door) {
		t.Error("the door with a pack access key")
	}
}

func TestSetupKeyPageSaysWhereTheKeyIs(t *testing.T) {
	f := setupKeyFront(t, `{"provider":null}`, false)
	f.Gate.CheckRequests, f.Gate.LocalKey = true, true
	if w := call(f, "GET", "/admin/settings", "", nil); w.Code != http.StatusFound || !strings.HasSuffix(w.Header().Get("Location"), "&where=computer") {
		t.Fatalf("laptop install: %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := enterSetupKey(f, "wrong-"+testSetupKey, "192.0.2.9"); !strings.Contains(w.Header().Get("Location"), "where=computer") {
		t.Fatalf("laptop install, wrong key: %q", w.Header().Get("Location"))
	}
	f.Gate.LocalKey = false
	if w := call(f, "GET", "/admin/settings", "", nil); strings.Contains(w.Header().Get("Location"), "where=") {
		t.Fatalf("a key from the environment: %q", w.Header().Get("Location"))
	}
	f.Gate.LocalKey, f.Gate.CheckRequests, f.Gate.Exposed = true, false, true
	if w := call(f, "GET", "/admin/settings", "", nil); strings.Contains(w.Header().Get("Location"), "where=") {
		t.Fatalf("reachable install: %q", w.Header().Get("Location"))
	}
}
