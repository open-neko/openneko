package webfront

import (
	"container/list"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/open-neko/neko/apps/openneko/internal/secrets"
)

const (
	SetupKeyEnv       = "OPENNEKO_SETUP_KEY"
	SetupKeyMinLength = 32
	SetupCookie       = "openneko_setup"
	SetupKeyPage      = "/signin/setup-key"
	setupKeyAPI       = "/api/v1/auth/setup-key"
	setupCookieTTL    = 2 * time.Hour
	setupFailWindow   = 10 * time.Minute
)

// SetupWrongDelay is the wait before the answer to a wrong setup key.
const SetupWrongDelay = time.Second

const (
	setupKeyAsk         = "Enter the setup key to open OpenNeko. On the computer that runs OpenNeko, the command openneko setup-key shows it."
	setupKeyMissing     = "This OpenNeko waits for its owner to finish the setup with a setup key."
	setupKeyWrongCode   = "wrong"
	setupKeyMissingCode = "missing"
)

// SetupKeyNeeded is the code of the answer that refuses a request until the
// owner finishes the setup with the setup key.
const SetupKeyNeeded = "setup_key_needed"

// LoopbackHost is true for a host name or an address of this computer only.
func LoopbackHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip, err := netip.ParseAddr(strings.Trim(host, "[]"))
	return err == nil && ip.IsLoopback()
}

// ReachableURL is true when the host of a public URL is not this computer
// only, so other computers open OpenNeko at that address. A URL that
// OpenNeko cannot read counts as reachable, except a loopback host and port
// with no scheme.
func ReachableURL(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false
	}
	normalized, ok := normalizePublicURL(raw)
	if !ok && !strings.Contains(raw, "://") {
		if bare, bareOK := normalizePublicURL("http://" + raw); bareOK && loopbackURL(bare) {
			return false
		}
	}
	return !ok || !loopbackURL(normalized)
}

func loopbackURL(normalized string) bool {
	u, err := url.Parse(normalized)
	return err == nil && LoopbackHost(u.Hostname())
}

const (
	localSetupKeySection = "install.setup"
	localSetupKeyName    = "SETUP_KEY"
)

// LocalSetupKey returns the setup key that this install made for itself in
// its local secret store, and makes one the first time.
func LocalSetupKey(dir string) (string, error) {
	var key string
	err := secrets.Change(dir, func(store secrets.Store) (secrets.Store, error) {
		if key = store[localSetupKeySection][localSetupKeyName]; len(key) >= SetupKeyMinLength {
			return nil, nil
		}
		made, err := randomURL(36)
		if err != nil {
			return nil, err
		}
		key = made
		return secrets.Set(store, localSetupKeySection, localSetupKeyName, key)
	})
	if err != nil {
		return "", err
	}
	return key, nil
}

// SavedLocalSetupKey returns the setup key that this install made for itself,
// or "" when it made none yet. It makes no key.
func SavedLocalSetupKey(dir string) (string, error) {
	store, err := secrets.Read(dir)
	if err != nil {
		return "", err
	}
	if key := store[localSetupKeySection][localSetupKeyName]; len(key) >= SetupKeyMinLength {
		return key, nil
	}
	return "", nil
}

// DemoStack is true for the demo of `openneko start --mode demo`. The demo
// holds sample data only.
func DemoStack() bool { return os.Getenv("OPENNEKO_STACK_MODE") == "demo" }

// CheckSetupKey refuses to start a web that other computers can reach, or
// that keeps its settings in the shared store, while sign-in is not on and
// no good setup key is set. With sign-in on, it ignores the key. It returns
// the key that web uses.
func CheckSetupKey(reachable, shared bool, status AuthStatus, key string) (string, error) {
	if status.Live() {
		if len(key) < SetupKeyMinLength {
			return "", nil
		}
		return key, nil
	}
	if key != "" && len(key) < SetupKeyMinLength {
		return "", fmt.Errorf("%s is too short: use at least %d characters", SetupKeyEnv, SetupKeyMinLength)
	}
	if (!reachable && !shared) || key != "" {
		return key, nil
	}
	cause := "other computers can reach this install by its address or its public URL"
	if !reachable {
		cause = "this install keeps its settings in a shared store"
	}
	if status.Unknown {
		return "", fmt.Errorf("OpenNeko cannot read its saved settings, so it cannot tell whether sign-in is on, and %s; set %s to a key of %d or more characters from your secret store, then start again", cause, SetupKeyEnv, SetupKeyMinLength)
	}
	return "", fmt.Errorf("sign-in is off and %s, so web needs %s: set it to a key of %d or more characters from your secret store, then start again", cause, SetupKeyEnv, SetupKeyMinLength)
}

const (
	setupFailPeers  = 4096
	setupWaitersMax = 64
)

type setupFails struct {
	mu      sync.Mutex
	peers   map[string]*list.Element
	order   list.List
	waiters atomic.Int32
}

type setupPeerFails struct {
	peer       string
	reportedAt time.Time
	unreported int
}

// add counts a wrong key from the address. It returns the wrong keys to put
// in one audit row: at most one row for each address and window. It keeps at
// most setupFailPeers addresses and drops the oldest first.
func (f *setupFails) add(peer string, now time.Time) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	since := now.Add(-setupFailWindow)
	if f.peers == nil {
		f.peers = map[string]*list.Element{}
	}
	for e := f.order.Front(); e != nil; e = f.order.Front() {
		pf := e.Value.(*setupPeerFails)
		if pf.peer == peer || !pf.reportedAt.Before(since) || pf.unreported != 0 {
			break
		}
		f.drop(e)
	}
	e, ok := f.peers[peer]
	if !ok {
		for f.order.Len() >= setupFailPeers {
			f.drop(f.order.Front())
		}
		e = f.order.PushBack(&setupPeerFails{peer: peer})
		f.peers[peer] = e
	} else {
		f.order.MoveToBack(e)
	}
	pf := e.Value.(*setupPeerFails)
	pf.unreported++
	if !pf.reportedAt.IsZero() && pf.reportedAt.After(since) {
		return 0
	}
	n := pf.unreported
	pf.reportedAt, pf.unreported = now, 0
	return n
}

func (f *setupFails) drop(e *list.Element) {
	delete(f.peers, e.Value.(*setupPeerFails).peer)
	f.order.Remove(e)
}

// wait holds a wrong key for delay. Above setupWaitersMax waiting tries, it
// returns at once.
func (f *setupFails) wait(ctx context.Context, delay time.Duration) {
	if f.waiters.Add(1) > setupWaitersMax {
		f.waiters.Add(-1)
		return
	}
	defer f.waiters.Add(-1)
	t := time.NewTimer(delay)
	defer t.Stop()
	select {
	case <-t.C:
	case <-ctx.Done():
	}
}

// setupPeer is the address of the connection. OpenNeko trusts no proxy
// header for it, as for the access key audit.
func setupPeer(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (g *Gate) setupMAC(ctx context.Context, expires int64) string {
	secret := g.sessionSecret()
	if len(secret) < 32 || g.SetupKey == "" {
		return ""
	}
	keySum := sha256.Sum256([]byte(g.SetupKey))
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("setup-key:v2." + strconv.FormatInt(expires, 10) + "." + hex.EncodeToString(keySum[:]) + "." + g.Status(ctx).SignInStamp))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (g *Gate) setupCookieValue(ctx context.Context) (string, time.Time, error) {
	expires := g.now().Add(setupCookieTTL)
	mac := g.setupMAC(ctx, expires.Unix())
	if mac == "" {
		return "", time.Time{}, errors.New("the setup cookie cannot be signed")
	}
	return strconv.FormatInt(expires.Unix(), 10) + "." + mac, expires, nil
}

func (g *Gate) validSetupCookie(r *http.Request) bool {
	c, err := r.Cookie(SetupCookie)
	if err != nil {
		return false
	}
	stamp, mac, ok := strings.Cut(c.Value, ".")
	if !ok {
		return false
	}
	expires, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil || expires < g.now().Unix() || expires > g.now().Add(setupCookieTTL).Unix() {
		return false
	}
	want := g.setupMAC(r.Context(), expires)
	return want != "" && subtle.ConstantTimeCompare([]byte(mac), []byte(want)) == 1
}

func (g *Gate) setupKeyMatches(given string) bool {
	if g.SetupKey == "" {
		return false
	}
	a := sha256.Sum256([]byte(given))
	b := sha256.Sum256([]byte(g.SetupKey))
	return subtle.ConstantTimeCompare(a[:], b[:]) == 1
}

var setupOpenPaths = []string{SetupKeyPage, setupKeyAPI, "/api/v1/version"}

func setupOpenPath(p string) bool { return slices.Contains(setupOpenPaths, p) }

var personFreePaths = map[string]bool{
	"/api/v1/auth/status": true, "/api/v1/auth/begin": true, "/api/v1/auth/callback": true,
	"/api/v1/auth/device/code": true, "/api/v1/auth/device/token": true,
	oauthRegisterPath: true, oauthTokenPath: true,
}

var personFreeTemplates = map[string]bool{
	"/api/v1/hooks/{workflowId}": true, "/api/v1/hooks/{workflowId}/result/{runId}": true, "/api/v1/hooks/packs/{packId}": true,
	"/api/v1/channels/{channelId}/inbound": true,
	"/api/v1/workflows/{workflowId}/runs":  true, "/api/v1/workflows/{workflowId}/runs/{runId}": true,
	"/api/v1/workflows/{workflowId}/runs/{runId}/artifact":    true,
	"/api/v1/integrations/connect/{plugin}/callback":          true,
	"/api/v1/pack-accounts/{packId}/{connectionKey}/callback": true,
}

// personFreeRoute is true for a route that checks its own caller: a
// signature, a token, a pack access key, or a signed state cookie of the
// browser that started the flow. Such a route never acts as the solo
// administrator for a caller with no credential. It decides by the route
// that the router picks.
func personFreeRoute(r *http.Request) bool {
	if strings.HasPrefix(r.URL.EscapedPath(), "/.well-known/") {
		return true
	}
	route := matchedRoute(r)
	if route == doorPath {
		return packKeyBearer.MatchString(r.Header.Get("Authorization"))
	}
	return personFreePaths[route] || personFreeTemplates[route]
}

// allowSetup answers a request from another computer with sign-in off.
// A route that checks its own caller follows its own rule; every other
// route needs the setup key.
func (g *Gate) allowSetup(w http.ResponseWriter, r *http.Request, isAPI bool) bool {
	if setupOpenPath(r.URL.Path) || personFreeRoute(r) || g.validSetupCookie(r) {
		return true
	}
	message := setupKeyAsk
	if g.SetupKey == "" {
		message = setupKeyMissing
	}
	if isAPI || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": message, "code": SetupKeyNeeded})
		return false
	}
	returnTo := r.URL.EscapedPath()
	if r.URL.RawQuery != "" {
		returnTo += "?" + r.URL.RawQuery
	}
	page := SetupKeyPage + "?returnTo=" + encodeURIComponent(returnTo)
	if g.keyOnThisComputer() {
		page += "&where=computer"
	}
	http.Redirect(w, r, page, http.StatusFound)
	return false
}

// keyOnThisComputer is true when the setup key is in the local secret store
// of a loopback install, so the command on this computer shows it.
func (g *Gate) keyOnThisComputer() bool {
	return g.LocalKey && g.CheckRequests && !g.Exposed && !g.Shared
}

var forwardHeaders = []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-Ip",
	"Via", "Cf-Connecting-Ip", "True-Client-Ip", "X-Client-Ip", "X-Forwarded-Server", "Fly-Client-Ip"}

// localRequest is true for a request that this computer sends straight to
// web: from a loopback address or the local socket, to a loopback host, with
// no proxy header, and from no page of another origin.
func (g *Gate) localRequest(r *http.Request) bool {
	if !g.PeerUnknown {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			host = r.RemoteAddr
		}
		if host != "" && host != "@" && !LoopbackHost(host) {
			return false
		}
	}
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = r.Host
	}
	if !LoopbackHost(host) {
		return false
	}
	for _, h := range forwardHeaders {
		if _, ok := r.Header[h]; ok {
			return false
		}
	}
	return localOrigin(r)
}

// localOrigin is true for a request that no other page sends: a request
// with no browser marks, a page of this exact origin, or a page load that
// the person starts.
func localOrigin(r *http.Request) bool {
	safe := r.Method == http.MethodGet || r.Method == http.MethodHead
	if sites, ok := r.Header["Sec-Fetch-Site"]; ok {
		switch strings.ToLower(strings.TrimSpace(strings.Join(sites, ","))) {
		case "same-origin", "none":
		default:
			if !safe || !strings.EqualFold(r.Header.Get("Sec-Fetch-Mode"), "navigate") {
				return false
			}
		}
	}
	origins, ok := r.Header["Origin"]
	if !ok {
		return true
	}
	origin := strings.TrimSpace(strings.Join(origins, ","))
	if origin == "null" {
		return safe || r.Method == http.MethodOptions
	}
	u, err := url.Parse(origin)
	if err != nil || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if !strings.EqualFold(u.Scheme, scheme) {
		return false
	}
	own := originHostPort(r.Host, scheme)
	return own != "" && originHostPort(u.Host, scheme) == own
}

func originHostPort(hostPort, scheme string) string {
	host, port, err := net.SplitHostPort(hostPort)
	if err != nil {
		host, port = hostPort, ""
	}
	if port == "" {
		port = "80"
		if scheme == "https" {
			port = "443"
		}
	}
	host = strings.ToLower(strings.Trim(host, "[]"))
	if host == "" {
		return ""
	}
	return net.JoinHostPort(host, port)
}

// fromOtherComputer is true when the request needs the setup key or sign-in:
// other computers reach the whole install, or this request does not come
// from this computer, or a saved public URL lets a proxy in.
func (g *Gate) fromOtherComputer(r *http.Request) bool {
	if g.Exposed {
		return true
	}
	return g.CheckRequests && (!g.localRequest(r) || g.Status(r.Context()).SavedURLReach)
}

func (g *Gate) reachableStatus(r *http.Request) (AuthStatus, bool) {
	if !g.fromOtherComputer(r) {
		return AuthStatus{}, false
	}
	return g.Status(r.Context()), true
}

// setupKeyWindow is true while the setup key opens this install for the
// request: it comes from another computer, and no administrator signed in
// through a live provider yet.
func (g *Gate) setupKeyWindow(r *http.Request) bool {
	status, reachable := g.reachableStatus(r)
	return reachable && !status.Unknown && !(status.Live() && status.AdminSignedIn)
}

// setupCookieOnly is true for a request that holds a valid setup cookie and
// no session. A session wins over the setup cookie.
func (g *Gate) setupCookieOnly(r *http.Request) bool {
	if c, err := r.Cookie(SessionCookie); err == nil && g.SessionUserID(c.Value) != "" {
		return false
	}
	return r.Header.Get("Authorization") == "" && g.validSetupCookie(r)
}

// SetupGrant is true when a request acts as the first administrator by its
// setup cookie while sign-in is live but no administrator signed in yet.
func (g *Gate) SetupGrant(r *http.Request) bool {
	status, reachable := g.reachableStatus(r)
	return reachable && status.Live() && !status.AdminSignedIn && g.setupCookieOnly(r)
}

// SetupKeyOpens is true while the setup key still opens this install with
// sign-in live: no administrator signed in through the provider yet.
func (g *Gate) SetupKeyOpens(status AuthStatus) bool {
	return g.SetupKey != "" && (g.Exposed || g.CheckRequests) && status.Live() && !status.AdminSignedIn
}

// InSetupWindow is true for a request from another computer while no
// sign-in provider is live.
func (g *Gate) InSetupWindow(r *http.Request) bool {
	status, reachable := g.reachableStatus(r)
	return reachable && !status.Unknown && !status.Live()
}

// localReturnPath keeps a path of this site only. A browser drops tab, CR
// and LF from a URL and reads a backslash as a slash, so the check does too.
func localReturnPath(raw string) string {
	cleaned := strings.Map(func(r rune) rune {
		switch r {
		case '\t', '\r', '\n':
			return -1
		case '\\':
			return '/'
		}
		return r
	}, raw)
	u, err := url.Parse(cleaned)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || u.Opaque != "" ||
		!strings.HasPrefix(cleaned, "/") || strings.HasPrefix(cleaned, "//") || strings.HasPrefix(u.Path, SetupKeyPage) {
		return "/"
	}
	return cleaned
}

func (g *Gate) setupKeyPageURL(code, returnTo string) string {
	q := url.Values{}
	q.Set("error", code)
	if returnTo != "/" {
		q.Set("returnTo", returnTo)
	}
	if g.keyOnThisComputer() {
		q.Set("where", "computer")
	}
	return SetupKeyPage + "?" + q.Encode()
}

func (a *API) setupKeyEnter(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := r.ParseForm(); err != nil {
		http.Redirect(w, r, a.Gate.setupKeyPageURL(setupKeyWrongCode, "/"), http.StatusSeeOther)
		return
	}
	returnTo := localReturnPath(r.PostForm.Get("returnTo"))
	g := a.Gate
	if !g.setupKeyWindow(r) {
		if !g.fromOtherComputer(r) {
			http.Redirect(w, r, returnTo, http.StatusSeeOther)
			return
		}
		http.Redirect(w, r, signInErrorPath(signInErrorSignInOn), http.StatusSeeOther)
		return
	}
	if g.SetupKey == "" {
		http.Redirect(w, r, a.Gate.setupKeyPageURL(setupKeyMissingCode, returnTo), http.StatusSeeOther)
		return
	}
	peer := setupPeer(r)
	if !g.setupKeyMatches(strings.TrimSpace(r.PostForm.Get("key"))) {
		if tries := g.setupFails.add(peer, g.now()); tries > 0 {
			a.auditSetupKey(r, "setup_key.refused", map[string]any{"address": peer, "wrongKeys": tries})
		}
		g.setupFails.wait(r.Context(), g.WrongKeyDelay)
		http.Redirect(w, r, a.Gate.setupKeyPageURL(setupKeyWrongCode, returnTo), http.StatusSeeOther)
		return
	}
	value, expires, err := g.setupCookieValue(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: SetupCookie, Value: value, Path: "/", Expires: expires,
		HttpOnly: true, Secure: a.secureCookie(r), SameSite: http.SameSiteStrictMode})
	a.auditSetupKey(r, "setup_key.used", map[string]any{"address": peer})
	http.Redirect(w, r, returnTo, http.StatusSeeOther)
}

func (a *API) auditSetupKey(r *http.Request, event string, payload map[string]any) {
	orgID, err := a.OrgID(r.Context())
	if err != nil || orgID == "" {
		return
	}
	a.recordAudit(r.Context(), auditEvent{OrgID: orgID, EntityKind: "install", EntityID: orgID, Event: event, Payload: payload})
}
