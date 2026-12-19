package webfront

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/open-neko/neko/apps/openneko/internal/testpg"
)

const testSetupKey = "kx7Qp2mV9sLw4Rt8Yb3Nc6Hd1Fg5Jz0Ae"

func setupKeyFront(t *testing.T, status string, exposed bool) *Front {
	t.Helper()
	delay := setupWrongDelay
	setupWrongDelay = 0
	t.Cleanup(func() { setupWrongDelay = delay })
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
	for _, p := range []string{"/api/v1/auth/session", "/api/v1/admin/signin/status", "/api/v1/sso/setup/status", "/api/v1/hooks/x"} {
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

func TestCheckSetupKey(t *testing.T) {
	off, on, unread := AuthStatus{}, AuthStatus{Provider: []byte(`{"pluginName":"scalekit"}`)}, AuthStatus{Unknown: true}
	for _, c := range []struct {
		reachable bool
		status    AuthStatus
		key, uses string
		refused   string
	}{
		{reachable: false, status: off},
		{reachable: true, status: on},
		{reachable: true, status: on, key: "q7v9"},
		{reachable: true, status: on, key: testSetupKey, uses: testSetupKey},
		{reachable: true, status: off, refused: "sign-in is off"},
		{reachable: true, status: unread, refused: "cannot read its saved settings"},
		{reachable: true, status: off, key: "q7v9", refused: "too short"},
		{reachable: false, status: off, key: "q7v9", refused: "too short"},
		{reachable: true, status: off, key: testSetupKey, uses: testSetupKey},
	} {
		uses, err := CheckSetupKey(c.reachable, c.status, c.key)
		if c.refused == "" && (err != nil || uses != c.uses) {
			t.Errorf("%+v: %q %v", c, uses, err)
		}
		if c.refused != "" && (err == nil || !strings.Contains(err.Error(), c.refused)) {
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

func TestSavedPublicURLMakesTheInstallReachable(t *testing.T) {
	f := setupKeyFront(t, `{"provider":null}`, false)
	savePublicURL := func(u string) {
		seed(t, f.API.DB, `insert into llm_provider_config (org_id, scope, provider, config) values ('org', 'public-url', 'public-url', jsonb_build_object('url', $1::text))
			on conflict (org_id, scope) do update set config = excluded.config`, u)
		f.Gate.Reset()
	}
	savePublicURL("https://openneko.example.com")
	if w := call(f, "GET", "/api/v1/auth/session", "", nil); w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "setup key") {
		t.Fatalf("behind a proxy with no key: %d %s", w.Code, w.Body.String())
	}
	f.Gate.Demo = true
	if w := call(f, "GET", "/api/v1/auth/session", "", nil); w.Code != http.StatusOK {
		t.Fatalf("the demo: %d %s", w.Code, w.Body.String())
	}
	f.Gate.Demo = false
	savePublicURL("http://localhost:3000")
	if w := call(f, "GET", "/api/v1/auth/session", "", nil); w.Code != http.StatusOK {
		t.Fatalf("a laptop: %d %s", w.Code, w.Body.String())
	}
}

func TestPublicURLForOtherComputersWaitsForSignIn(t *testing.T) {
	f := setupKeyFront(t, `{"provider":null}`, false)
	f.Gate.SetupKey = ""
	if w := call(f, "PUT", "/api/v1/admin/public-url", `{"url":"https://openneko.example.com"}`, nil); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "Turn on sign-in") {
		t.Fatalf("a public address with sign-in off: %d %s", w.Code, w.Body.String())
	}
	if w := call(f, "PUT", "/api/v1/admin/public-url", `{"url":"http://localhost:3000"}`, nil); w.Code != http.StatusOK {
		t.Fatalf("a local address with sign-in off: %d %s", w.Code, w.Body.String())
	}
	seedSignInSecrets(t, f.Gate.SecretsDir, liveScalekit)
	f.Gate.Reset()
	if w := call(f, "PUT", "/api/v1/admin/public-url", `{"url":"https://openneko.example.com"}`, sessionCookie("admin")); w.Code != http.StatusOK {
		t.Fatalf("a public address with sign-in on: %d %s", w.Code, w.Body.String())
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

	setupWrongDelay = 50 * time.Millisecond
	start := time.Now()
	enterSetupKey(f, "wrong", "192.0.2.10")
	if time.Since(start) < setupWrongDelay {
		t.Fatal("a wrong key costs no delay")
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
	if w := enterSetupKey(f, testSetupKey, "192.0.2.1"); len(w.Result().Cookies()) != 0 {
		t.Fatal("the setup key gives a cookie after an administrator signed in")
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
