package webfront

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/open-neko/neko/apps/openneko/internal/appdir"
	"github.com/open-neko/neko/apps/openneko/internal/config"
	"github.com/open-neko/neko/apps/openneko/internal/secretenv"
	"github.com/open-neko/neko/apps/openneko/internal/statestore"
)

const (
	SessionCookie      = "openneko_session"
	providerCacheTTL   = time.Second
	adminCacheTTL      = 5 * time.Second
	deviceIdleDays     = 30
	lastUsedResolution = 60
)

var (
	bearerDevice = regexp.MustCompile(`(?i)^Bearer[ \t]+(onk_(?:dev|oat)_\S+)$`)
	deviceToken  = regexp.MustCompile(`^(onk_dev_[0-9a-f]{12})_[A-Za-z0-9_-]{43}$`)
)

// Gate applies the access table to a request: it reads the signed session cookie or a device token and the
// Administrators membership.
type Gate struct {
	SecretsDir string
	// PublicURL overrides OPENNEKO_PUBLIC_URL; tests set it.
	PublicURL string
	DB        *pgxpool.Pool
	// SessionSecret returns the cookie signing secret; nil reads
	// OPENNEKO_SESSION_SECRET or derives it from the secret-key file.
	SessionSecret func() (string, error)
	MarkerPath    string
	Now           func() time.Time
	// ModeCheck, when set, runs before the gate reads the local sign-in
	// settings. Its refusal closes the gate; until it passes, the gate keeps
	// no answer.
	ModeCheck func(context.Context) error
	// Shared is true when the saved settings live in the shared stores.
	Shared bool
	// Exposed is true when other computers can reach web. With sign-in off,
	// only a holder of SetupKey then passes.
	Exposed bool
	// CheckRequests is true when web listens on loopback only: with sign-in
	// off, a request that does not come from this computer then needs
	// SetupKey.
	CheckRequests bool
	// PeerUnknown is true in a container that Docker publishes on loopback:
	// the connection address is Docker's, so only the host and the proxy
	// headers tell a local request.
	PeerUnknown bool
	SetupKey    string
	// LocalKey is true when this install made SetupKey for itself in its
	// local secret store, so `openneko setup-key` on this computer shows it.
	LocalKey bool
	// WrongKeyDelay is the wait before the answer to a wrong setup key.
	WrongKeyDelay time.Duration

	setupFails setupFails

	liveMu sync.Mutex
	live   liveRecord

	mu       sync.Mutex
	provider *providerProbe
	marker   *markerState
	admins   map[string]adminProbe
	secret   string
}

type liveRecord struct {
	tried, to   bool
	from, stamp string
}

type providerProbe struct {
	status AuthStatus
	at     time.Time
	failed bool
}

// AuthStatus is the sign-in answer. Provider holds the provider object, or
// nil when sign-in is off. Unknown is true when OpenNeko cannot read the
// saved settings; the gate then refuses every request that needs sign-in.
type AuthStatus struct {
	Provider json.RawMessage
	Pending  json.RawMessage
	Unknown  bool
	// AdminSignedIn is true when an administrator signed in through the
	// live provider once. Until then, the setup key still opens a
	// reachable install.
	AdminSignedIn bool
	// SavedURLReach is true when the public URL that an admin saved names a
	// host that other computers can open. A proxy can then make each visitor
	// look local.
	SavedURLReach bool
	// SignInStamp changes with each change of the sign-in settings.
	SignInStamp string
}

const settingsUnreadable = "OpenNeko cannot read its saved settings. Ask the person who runs OpenNeko to check the install."

var errSettingsUnreadable = errors.New(settingsUnreadable)

func (s AuthStatus) Live() bool { return s.Provider != nil }

type adminProbe struct {
	admin bool
	at    time.Time
}

type markerState struct {
	found    bool
	provider json.RawMessage
}

func (g *Gate) now() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}

// Allow answers the request itself and returns false, or returns true when
// the request may go on.
func (g *Gate) Allow(w http.ResponseWriter, r *http.Request) bool {
	pathname := r.URL.Path
	isAPI := strings.HasPrefix(pathname, "/api/")
	policy, ok := PolicyFor(pathname)
	if !ok {
		if isAPI {
			writeJSON(w, http.StatusNotFound, "not found")
		} else {
			w.WriteHeader(http.StatusNotFound)
		}
		return false
	}
	if status, reachable := g.reachableStatus(r); reachable {
		if status.Unknown {
			refuseUnavailable(w, isAPI, settingsUnreadable)
			return false
		}
		if !status.Live() {
			return g.allowSetup(w, r, isAPI)
		}
		if !status.AdminSignedIn && g.setupCookieOnly(r) {
			return true
		}
	}
	if policy.Rule == Public || policy.Rule == Token {
		return true
	}
	status := g.Status(r.Context())
	if status.Unknown {
		refuseUnavailable(w, isAPI, settingsUnreadable)
		return false
	}
	if !status.Live() {
		return true
	}
	authorization := r.Header.Get("Authorization")
	userID := ""
	if c, err := r.Cookie(SessionCookie); err == nil {
		userID = g.SessionUserID(c.Value)
	}
	if userID == "" {
		_, id, err := g.Device(r.Context(), authorization)
		if err != nil {
			log.Printf("sign-in check: %v", err)
			refuseUnavailable(w, isAPI, signInUnavailable)
			return false
		}
		userID = id
	}
	if userID == "" && pathname == doorPath && packKeyBearer.MatchString(authorization) {
		return true
	}
	if userID == "" && pathname == doorPath {
		w.Header().Set("WWW-Authenticate", doorChallenge(requestBaseURL(r.Context(), g.DB, g.PublicURL, r), authorization != ""))
		writeJSON(w, http.StatusUnauthorized, "sign in first")
		return false
	}
	if userID == "" && authorization != "" && isAPI {
		writeJSON(w, http.StatusUnauthorized, "sign in again")
		return false
	}
	if userID == "" {
		returnTo := r.URL.EscapedPath()
		if r.URL.RawQuery != "" {
			returnTo += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, "/signin?returnTo="+encodeURIComponent(returnTo), http.StatusFound)
		return false
	}
	if policy.Rule != Admin {
		return true
	}
	admin, err := g.isAdministrator(r.Context(), userID)
	if err != nil {
		log.Printf("administrator check: %v", err)
		refuseUnavailable(w, isAPI, signInUnavailable)
		return false
	}
	if !admin {
		if isAPI {
			writeJSON(w, http.StatusForbidden, "admin only")
		} else {
			http.Redirect(w, r, "/", http.StatusFound)
		}
		return false
	}
	return true
}

const signInUnavailable = "OpenNeko cannot check your sign-in now. Try again in a minute."

func refuseUnavailable(w http.ResponseWriter, isAPI bool, message string) {
	w.Header().Set("Retry-After", "30")
	if isAPI {
		writeJSON(w, http.StatusServiceUnavailable, message)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusServiceUnavailable)
	_, _ = w.Write([]byte(message + "\n"))
}

func writeJSON(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}

func (g *Gate) sessionSecret() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.secret != "" {
		return g.secret
	}
	read := g.SessionSecret
	if read == nil {
		read = DefaultSessionSecret
	}
	secret, err := read()
	if err != nil {
		log.Printf("session secret: %v", err)
		return ""
	}
	g.secret = secret
	return secret
}

func DefaultSessionSecret() (string, error) {
	if s := secretenv.Get("OPENNEKO_SESSION_SECRET"); s != "" {
		return s, nil
	}
	if err := config.EnsureSecretKey(""); err != nil {
		return "", err
	}
	key, err := config.SigningSecret("", "session-cookie:v1")
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(key), nil
}

// SessionUserID returns the user of a valid signed session cookie, or "".
func (g *Gate) SessionUserID(value string) string {
	if value == "" {
		return ""
	}
	secret := g.sessionSecret()
	if len(secret) < 32 {
		return ""
	}
	parts := strings.Split(value, ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return ""
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(parts[0] + "." + parts[1]))
	expected := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(parts[2]), []byte(expected)) != 1 {
		return ""
	}
	expiresAt, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || expiresAt < g.now().Unix() {
		return ""
	}
	return parts[0]
}

// Device returns the installed app's device and user behind a bearer device
// token, or "" for both when the header holds no valid token.
func (g *Gate) Device(ctx context.Context, authorization string) (deviceID, userID string, err error) {
	m := bearerDevice.FindStringSubmatch(authorization)
	if m == nil || g.DB == nil {
		return "", "", nil
	}
	token := m[1]
	if strings.HasPrefix(token, oauthAccessPrefix) {
		return g.oauthDevice(ctx, token)
	}
	parsed := deviceToken.FindStringSubmatch(token)
	if parsed == nil {
		return "", "", nil
	}
	sum := sha256.Sum256([]byte(token))
	digest := hex.EncodeToString(sum[:])
	var id, verifier string
	var stale bool
	err = g.DB.QueryRow(ctx, `
		select d.id, d.user_id, d.token_verifier,
		       d.last_used_at < now() - make_interval(secs => $3) as stale
		from app_device d
		join app_user u on u.id = d.user_id and u.disabled_at is null
		where d.org_id = (select id from organization order by created_at, id limit 1)
		  and d.token_prefix = $1 and d.revoked_at is null
		  and d.last_used_at > now() - make_interval(days => $2)`,
		parsed[1], deviceIdleDays, lastUsedResolution).Scan(&id, &userID, &verifier, &stale)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	if subtle.ConstantTimeCompare([]byte(digest), []byte(verifier)) != 1 {
		return "", "", nil
	}
	if stale {
		_, _ = g.DB.Exec(ctx, `update app_device set last_used_at = now() where id = $1`, id)
	}
	return id, userID, nil
}

func (g *Gate) isAdministrator(ctx context.Context, userID string) (bool, error) {
	now := g.now()
	g.mu.Lock()
	if p, ok := g.admins[userID]; ok && now.Sub(p.at) < adminCacheTTL {
		g.mu.Unlock()
		return p.admin, nil
	}
	g.mu.Unlock()
	if g.DB == nil {
		return true, nil
	}
	var admin bool
	err := g.DB.QueryRow(ctx, `
		select exists (
		  select 1 from user_group g
		  join app_user u on u.id = $1 and u.org_id = g.org_id and u.disabled_at is null
		  join user_group_membership m on m.group_id = g.id and m.user_id = u.id
		  where g.org_id = (select id from organization order by created_at, id limit 1)
		    and g.slug = 'administrators')`, userID).Scan(&admin)
	if err != nil {
		return false, err
	}
	g.mu.Lock()
	if g.admins == nil {
		g.admins = map[string]adminProbe{}
	}
	g.admins[userID] = adminProbe{admin: admin, at: now}
	g.mu.Unlock()
	return admin, nil
}

// Reset drops the cached sign-in answer and marker, as resetAuthGateCaches()
// does in Node, so a settings change shows on the next request.
func (g *Gate) Reset() {
	g.mu.Lock()
	g.provider = nil
	g.marker = nil
	g.mu.Unlock()
}

// Status reads which sign-in provider is live, at most once a second. When
// the saved settings cannot be read, a marker file that names a live
// provider keeps sign-in on; else the answer is Unknown.
func (g *Gate) Status(ctx context.Context) AuthStatus {
	now := g.now()
	g.mu.Lock()
	if g.provider != nil && now.Sub(g.provider.at) < providerCacheTTL {
		status := g.provider.status
		g.mu.Unlock()
		return status
	}
	failedBefore := g.provider != nil && g.provider.failed
	g.mu.Unlock()
	modeErr := g.checkMode(ctx)
	if errors.Is(modeErr, statestore.ErrMarkedShared) {
		status := AuthStatus{Unknown: true}
		g.mu.Lock()
		g.provider = &providerProbe{status: status, at: now, failed: true}
		g.mu.Unlock()
		return status
	}
	status, err := g.fetchProvider(ctx)
	if errors.Is(err, errSettingsLost) {
		status = AuthStatus{Unknown: true}
		if !failedBefore {
			log.Printf("sign-in settings cannot be read: %v", err)
		}
	} else if err != nil {
		if provider := g.readMarker().provider; provider != nil {
			status = AuthStatus{Provider: provider, AdminSignedIn: true}
		} else {
			status = AuthStatus{Unknown: true}
		}
		if !failedBefore {
			log.Printf("sign-in settings cannot be read: %v", err)
		}
	} else {
		g.writeMarker(status.Provider)
	}
	if modeErr != nil {
		now = time.Time{}
	}
	g.mu.Lock()
	g.provider = &providerProbe{status: status, at: now, failed: err != nil}
	g.mu.Unlock()
	return status
}

func object(raw json.RawMessage) json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil
	}
	return trimmed
}

func pluginName(provider json.RawMessage) string {
	if provider == nil {
		return ""
	}
	var p struct {
		PluginName string `json:"pluginName"`
	}
	_ = json.Unmarshal(provider, &p)
	return p.PluginName
}

func DefaultMarkerPath() string {
	return filepath.Join(appdir.Config(), "auth-gate.json")
}

func (g *Gate) checkMode(ctx context.Context) error {
	if g.ModeCheck == nil {
		return nil
	}
	return g.ModeCheck(ctx)
}

func (g *Gate) markerPath() string {
	if g.MarkerPath != "" {
		return g.MarkerPath
	}
	return DefaultMarkerPath()
}

func (g *Gate) readMarker() markerState {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.marker != nil {
		return *g.marker
	}
	state := markerState{}
	if raw, err := os.ReadFile(g.markerPath()); err == nil {
		var parsed map[string]json.RawMessage
		if json.Unmarshal(raw, &parsed) == nil {
			if p, ok := parsed["provider"]; ok {
				state.found = true
				state.provider = object(p)
			}
		}
	}
	g.marker = &state
	return state
}

// writeMarker keeps the earlier file format. A read-only config
// folder leaves the marker stale and must not fail the request.
func (g *Gate) writeMarker(provider json.RawMessage) {
	previous := g.readMarker()
	g.mu.Lock()
	g.marker = &markerState{found: true, provider: provider}
	g.mu.Unlock()
	if previous.found && (previous.provider == nil) == (provider == nil) && pluginName(previous.provider) == pluginName(provider) {
		return
	}
	body := []byte(`{"provider":null}`)
	if provider != nil {
		var compact bytes.Buffer
		if json.Compact(&compact, provider) != nil {
			return
		}
		body = append(append([]byte(`{"provider":`), compact.Bytes()...), '}')
	}
	path := g.markerPath()
	if os.MkdirAll(filepath.Dir(path), 0o700) != nil {
		return
	}
	tmp := path + ".tmp-" + strconv.Itoa(os.Getpid())
	if os.WriteFile(tmp, body, 0o600) != nil {
		return
	}
	if os.Rename(tmp, path) != nil {
		_ = os.Remove(tmp)
	}
}

func encodeURIComponent(s string) string {
	const keep = "-_.!~*'()"
	var b strings.Builder
	for _, c := range []byte(s) {
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || strings.IndexByte(keep, c) >= 0 {
			b.WriteByte(c)
			continue
		}
		b.WriteString("%" + strings.ToUpper(hex.EncodeToString([]byte{c})))
	}
	return b.String()
}
