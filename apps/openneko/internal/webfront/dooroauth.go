package webfront

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// OpenNeko is the OAuth 2.1 authorization server of its own MCP endpoint
// (MCP authorization, 2026-07-28). A client is public: it holds no secret
// and proves itself with PKCE.
const (
	oauthResourceMetaPath = "/.well-known/oauth-protected-resource"
	oauthServerMetaPath   = "/.well-known/oauth-authorization-server"
	oauthAuthorizePath    = "/authorize"
	oauthTokenPath        = "/api/v1/auth/oauth/token"
	oauthRegisterPath     = "/api/v1/auth/oauth/register"

	oauthCodeTTL      = 5 * time.Minute
	oauthAccessTTL    = time.Hour
	oauthRefreshTTL   = deviceIdleDays * 24 * time.Hour
	oauthReplayGrace  = time.Minute
	oauthMaxClients   = 500
	oauthClientDocMax = 64 << 10
	oauthAccessPrefix = "onk_oat_"
)

var (
	oauthAccessToken = regexp.MustCompile(`^onk_oat_[A-Za-z0-9_-]{43}$`)
	oauthChallenge   = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	oauthVerifier    = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)
)

// requestBaseURL is the address that outside callers use for this install.
func requestBaseURL(ctx context.Context, db *pgxpool.Pool, configured string, r *http.Request) string {
	if saved, _ := storedPublicURL(ctx, db); saved != "" {
		return saved
	}
	if configured == "" {
		configured = os.Getenv("OPENNEKO_PUBLIC_URL")
	}
	configured = strings.TrimRight(strings.TrimSpace(configured), "/")
	if normalized, ok := normalizePublicURL(configured); ok {
		return normalized
	}
	if configured != "" {
		return configured
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// doorChallenge is the WWW-Authenticate value of a refused door request. It
// tells the client where the sign-in data is.
func doorChallenge(base string, hadToken bool) string {
	challenge := `Bearer resource_metadata="` + base + oauthResourceMetaPath + doorPath + `"`
	if hadToken {
		challenge = `Bearer error="invalid_token", resource_metadata="` + base + oauthResourceMetaPath + doorPath + `"`
	}
	return challenge
}

func (a *API) oauthResourceMeta(w http.ResponseWriter, r *http.Request) {
	base := a.publicBaseURL(r)
	sendJSON(w, http.StatusOK, map[string]any{
		"resource":                 base + doorPath,
		"authorization_servers":    []string{base},
		"bearer_methods_supported": []string{"header"},
		"resource_name":            "OpenNeko",
	})
}

func (a *API) oauthServerMeta(w http.ResponseWriter, r *http.Request) {
	base := a.publicBaseURL(r)
	sendJSON(w, http.StatusOK, map[string]any{
		"issuer":                                         base,
		"authorization_endpoint":                         a.appBaseURL(r) + oauthAuthorizePath,
		"token_endpoint":                                 base + oauthTokenPath,
		"registration_endpoint":                          base + oauthRegisterPath,
		"response_types_supported":                       []string{"code"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"none"},
		"client_id_metadata_document_supported":          true,
		"authorization_response_iss_parameter_supported": true,
	})
}

type oauthClient struct {
	ID           string
	Name         string
	RedirectURIs []string
}

type oauthProblem struct {
	Code    string
	Message string
}

func (p *oauthProblem) Error() string { return p.Message }

func oauthFail(code, format string, args ...any) *oauthProblem {
	return &oauthProblem{Code: code, Message: fmt.Sprintf(format, args...)}
}

func loopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// redirectTarget parses a redirect address that a client may use: https, or
// http on this machine.
func redirectTarget(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Fragment != "" || u.User != nil || len(raw) > 2000 {
		return nil, false
	}
	if u.Scheme == "https" || (u.Scheme == "http" && loopbackHost(u.Hostname())) {
		return u, true
	}
	return nil, false
}

// redirectRegistered is true when the client registered the address. A local
// client listens on a port that changes, so the port of an address on this
// machine does not count.
func redirectRegistered(registered []string, got string) bool {
	target, ok := redirectTarget(got)
	if !ok {
		return false
	}
	for _, raw := range registered {
		if raw == got {
			return true
		}
		known, ok := redirectTarget(raw)
		if ok && known.Scheme == "http" && target.Scheme == "http" && known.Hostname() == target.Hostname() &&
			known.Path == target.Path && known.RawQuery == target.RawQuery {
			return true
		}
	}
	return false
}

var oauthClientDocClient = func() *http.Client {
	c := guardedClient(func(ip net.IP) error {
		if webhookAddressBlocked(ip) {
			return errors.New("OpenNeko reads a client document from a public address only")
		}
		return nil
	})
	c.Timeout = 5 * time.Second
	return c
}

// clientDocument reads a Client ID Metadata Document: the client's ID is the
// https address of a JSON document that names the client.
func clientDocument(ctx context.Context, clientID string) (oauthClient, error) {
	u, err := url.Parse(clientID)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Path == "" || u.Path == "/" || u.Fragment != "" || u.User != nil {
		return oauthClient{}, oauthFail("invalid_client", "The client's address is not valid.")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, clientID, nil)
	if err != nil {
		return oauthClient{}, oauthFail("invalid_client", "The client's address is not valid.")
	}
	req.Header.Set("Accept", "application/json")
	res, err := oauthClientDocClient().Do(req)
	if err != nil {
		return oauthClient{}, oauthFail("invalid_client", "OpenNeko could not read the client's data at %s.", u.Host)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, oauthClientDocMax+1))
	if err != nil || res.StatusCode != http.StatusOK || len(raw) > oauthClientDocMax {
		return oauthClient{}, oauthFail("invalid_client", "OpenNeko could not read the client's data at %s.", u.Host)
	}
	var doc struct {
		ClientID     string   `json:"client_id"`
		ClientName   string   `json:"client_name"`
		RedirectURIs []string `json:"redirect_uris"`
	}
	if json.Unmarshal(raw, &doc) != nil || doc.ClientID != clientID || len(doc.RedirectURIs) == 0 {
		return oauthClient{}, oauthFail("invalid_client", "The client's data at %s is not valid.", u.Host)
	}
	name := normalizeDeviceName(doc.ClientName)
	if strings.TrimSpace(doc.ClientName) == "" {
		name = u.Host
	}
	return oauthClient{ID: clientID, Name: name, RedirectURIs: doc.RedirectURIs}, nil
}

func (a *API) oauthClientByID(ctx context.Context, orgID, clientID string) (oauthClient, error) {
	if strings.HasPrefix(clientID, "https://") {
		return clientDocument(ctx, clientID)
	}
	c := oauthClient{ID: clientID}
	var uris []byte
	err := a.DB.QueryRow(ctx, `select name, redirect_uris from oauth_client where org_id = $1 and id = $2`, orgID, clientID).Scan(&c.Name, &uris)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, oauthFail("invalid_client", "OpenNeko does not know this client. Connect it again from the client.")
	}
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal(uris, &c.RedirectURIs)
}

// oauthRegister is Dynamic Client Registration (RFC 7591) for a client that
// has no metadata document.
func (a *API) oauthRegister(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in struct {
		ClientName   string   `json:"client_name"`
		RedirectURIs []string `json:"redirect_uris"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, maxBody)).Decode(&in) != nil || len(in.RedirectURIs) == 0 || len(in.RedirectURIs) > 10 {
		sendOAuthError(w, http.StatusBadRequest, "invalid_client_metadata", "redirect_uris is required")
		return
	}
	for _, raw := range in.RedirectURIs {
		if _, ok := redirectTarget(raw); !ok {
			sendOAuthError(w, http.StatusBadRequest, "invalid_redirect_uri", "a redirect address must use https, or http on this machine")
			return
		}
	}
	orgID, err := a.OrgID(ctx)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	secret, err := randomURL(18)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	id := "onk_client_" + secret
	name := normalizeDeviceName(in.ClientName)
	uris, _ := json.Marshal(in.RedirectURIs)
	var created time.Time
	err = pgx.BeginFunc(ctx, a.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtext($1))`, "openneko.oauth-client:"+orgID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `delete from oauth_client c where c.org_id = $1 and c.created_at < now() - interval '90 days'
			and not exists (select 1 from app_device d where d.oauth_client_id = c.id and d.revoked_at is null)`, orgID); err != nil {
			return err
		}
		var count int
		if err := tx.QueryRow(ctx, `select count(*)::int from oauth_client where org_id = $1`, orgID).Scan(&count); err != nil {
			return err
		}
		if count >= oauthMaxClients {
			return errTooManyDevices
		}
		return tx.QueryRow(ctx, `insert into oauth_client (id, org_id, name, redirect_uris) values ($1, $2, $3, $4) returning created_at`,
			id, orgID, name, uris).Scan(&created)
	})
	if errors.Is(err, errTooManyDevices) {
		sendOAuthError(w, http.StatusTooManyRequests, "temporarily_unavailable", "too many clients wait for approval; try again later")
		return
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	sendJSON(w, http.StatusCreated, map[string]any{
		"client_id":                  id,
		"client_id_issued_at":        created.Unix(),
		"client_name":                name,
		"redirect_uris":              in.RedirectURIs,
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	})
}

type oauthRequest struct {
	Client      oauthClient
	RedirectURI string
	Challenge   string
	State       string
}

// oauthAuthorizeRequest checks the query of an authorization request.
func (a *API) oauthAuthorizeRequest(ctx context.Context, r *http.Request, orgID string, q url.Values) (oauthRequest, error) {
	clientID := q.Get("client_id")
	if clientID == "" || len(clientID) > 2000 {
		return oauthRequest{}, oauthFail("invalid_request", "The request names no client.")
	}
	client, err := a.oauthClientByID(ctx, orgID, clientID)
	if err != nil {
		return oauthRequest{}, err
	}
	req := oauthRequest{Client: client, RedirectURI: q.Get("redirect_uri"), Challenge: q.Get("code_challenge"), State: q.Get("state")}
	if !redirectRegistered(client.RedirectURIs, req.RedirectURI) {
		return req, oauthFail("invalid_request", "The client did not register the address that it asks OpenNeko to answer.")
	}
	if q.Get("response_type") != "code" {
		return req, oauthFail("unsupported_response_type", "The client asks for a kind of answer that OpenNeko does not give.")
	}
	if q.Get("code_challenge_method") != "S256" || !oauthChallenge.MatchString(req.Challenge) {
		return req, oauthFail("invalid_request", "The client sent no valid PKCE challenge.")
	}
	if resource := q.Get("resource"); resource != "" && strings.TrimRight(resource, "/") != a.publicBaseURL(r)+doorPath {
		return req, oauthFail("invalid_target", "The client asks for access to another server.")
	}
	if len(req.State) > 2000 {
		return req, oauthFail("invalid_request", "The request is too long.")
	}
	return req, nil
}

func oauthRedirect(target string, params map[string]string) string {
	u, _ := url.Parse(target)
	q := u.Query()
	for k, v := range params {
		if v != "" {
			q.Set(k, v)
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// oauthConsent is GET /api/v1/my/oauth/authorize: what the consent page shows.
func (a *API) oauthConsent(w http.ResponseWriter, r *http.Request) {
	orgID, _, ok := a.browserUser(w, r)
	if !ok {
		return
	}
	req, err := a.oauthAuthorizeRequest(r.Context(), r, orgID, r.URL.Query())
	if !a.oauthAnswerProblem(w, r, err) {
		return
	}
	target, _ := redirectTarget(req.RedirectURI)
	sendJSON(w, http.StatusOK, map[string]any{
		"clientName":   req.Client.Name,
		"redirectHost": target.Hostname(),
		"local":        target.Scheme == "http",
	})
}

func (a *API) oauthAnswerProblem(w http.ResponseWriter, r *http.Request, err error) bool {
	var problem *oauthProblem
	if errors.As(err, &problem) {
		sendError(w, http.StatusBadRequest, problem.Message)
		return false
	}
	if err != nil {
		a.fail(w, r, err)
		return false
	}
	return true
}

// oauthDecide is POST /api/v1/my/oauth/authorize: the person approves or
// denies the client. The answer holds the address that the browser opens.
func (a *API) oauthDecide(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if http.NewCrossOriginProtection().Check(r) != nil {
		sendError(w, http.StatusForbidden, "approve a client on the OpenNeko page")
		return
	}
	orgID, userID, ok := a.browserUser(w, r)
	if !ok {
		return
	}
	body, _ := readBody(r)
	rawApprove, _ := field(body, "approve")
	approve, isBool := rawApprove.(bool)
	rawQuery, _ := field(body, "query")
	query, isText := rawQuery.(string)
	if !isBool || !isText {
		sendError(w, http.StatusBadRequest, "approve and query are required")
		return
	}
	q, err := url.ParseQuery(strings.TrimPrefix(query, "?"))
	if err != nil {
		sendError(w, http.StatusBadRequest, "The request is not valid.")
		return
	}
	req, err := a.oauthAuthorizeRequest(ctx, r, orgID, q)
	if !a.oauthAnswerProblem(w, r, err) {
		return
	}
	issuer := a.publicBaseURL(r)
	if !approve {
		sendJSON(w, http.StatusOK, map[string]string{"redirect": oauthRedirect(req.RedirectURI,
			map[string]string{"error": "access_denied", "state": req.State, "iss": issuer})})
		return
	}
	code, err := randomURL(32)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if _, err := a.DB.Exec(ctx, `delete from oauth_code where expires_at < now()`); err != nil {
		a.fail(w, r, err)
		return
	}
	if _, err := a.DB.Exec(ctx, `insert into oauth_code (digest, org_id, user_id, client_id, client_name, redirect_uri, code_challenge, expires_at)
		values ($1, $2, $3, $4, $5, $6, $7, now() + make_interval(secs => $8))`,
		sha256Hex(code), orgID, userID, req.Client.ID, req.Client.Name, req.RedirectURI, req.Challenge, oauthCodeTTL.Seconds()); err != nil {
		a.fail(w, r, err)
		return
	}
	a.recordAudit(ctx, auditEvent{OrgID: orgID, EntityKind: "device", EntityID: req.Client.ID, Event: "client_approved",
		Payload: map[string]any{"userId": userID, "deviceName": req.Client.Name}})
	w.Header().Set("Cache-Control", "no-store")
	sendJSON(w, http.StatusOK, map[string]string{"redirect": oauthRedirect(req.RedirectURI,
		map[string]string{"code": code, "state": req.State, "iss": issuer})})
}

func sendOAuthError(w http.ResponseWriter, status int, code, description string) {
	w.Header().Set("Cache-Control", "no-store")
	sendJSON(w, status, map[string]string{"error": code, "error_description": description})
}

// oauthToken is the token endpoint: it trades a code or a refresh token for
// an access token and a new refresh token.
func (a *API) oauthToken(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	if err := r.ParseForm(); err != nil {
		sendOAuthError(w, http.StatusBadRequest, "invalid_request", "send the request as form data")
		return
	}
	ctx := r.Context()
	orgID, err := a.OrgID(ctx)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	form := r.PostForm
	var deviceID string
	var out map[string]any
	err = pgx.BeginFunc(ctx, a.DB, func(tx pgx.Tx) error {
		var err error
		switch form.Get("grant_type") {
		case "authorization_code":
			deviceID, err = oauthRedeemCode(ctx, tx, orgID, form)
		case "refresh_token":
			deviceID, err = oauthRefresh(ctx, tx, orgID, form)
		default:
			return oauthFail("unsupported_grant_type", "grant_type must be authorization_code or refresh_token")
		}
		if err != nil || deviceID == "" {
			return err
		}
		out, err = oauthIssue(ctx, tx, deviceID)
		return err
	})
	var problem *oauthProblem
	if errors.As(err, &problem) {
		sendOAuthError(w, http.StatusBadRequest, problem.Code, problem.Message)
		return
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if out == nil {
		sendOAuthError(w, http.StatusBadRequest, "invalid_grant", "the code or the refresh token is not valid")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	sendJSON(w, http.StatusOK, out)
}

// oauthRedeemCode and oauthRefresh return "" with no error when the caller
// must get invalid_grant and the transaction must still commit.
func oauthRedeemCode(ctx context.Context, tx pgx.Tx, orgID string, form url.Values) (string, error) {
	invalid := oauthFail("invalid_grant", "the code is not valid")
	var userID, clientID, clientName, redirectURI, challenge string
	var live bool
	err := tx.QueryRow(ctx, `delete from oauth_code where org_id = $1 and digest = $2
		returning user_id, client_id, client_name, redirect_uri, code_challenge, expires_at > now()`,
		orgID, sha256Hex(form.Get("code"))).Scan(&userID, &clientID, &clientName, &redirectURI, &challenge, &live)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", invalid
	}
	if err != nil {
		return "", err
	}
	verifier := form.Get("code_verifier")
	sum := sha256.Sum256([]byte(verifier))
	proof := base64.RawURLEncoding.EncodeToString(sum[:])
	if !live || form.Get("client_id") != clientID || form.Get("redirect_uri") != redirectURI ||
		!oauthVerifier.MatchString(verifier) || subtle.ConstantTimeCompare([]byte(proof), []byte(challenge)) != 1 {
		return "", nil
	}
	fingerprint := make([]byte, 6)
	if _, err := rand.Read(fingerprint); err != nil {
		return "", err
	}
	var deviceID string
	err = tx.QueryRow(ctx, `insert into app_device (org_id, user_id, name, token_prefix, token_verifier, kind, oauth_client_id)
		select $1, u.id, $3, $4, 'oauth', 'door', $5 from app_user u where u.id = $2 and u.disabled_at is null
		returning id::text`, orgID, userID, clientName, "onk_dev_"+hex.EncodeToString(fingerprint), clientID).Scan(&deviceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", invalid
	}
	return deviceID, err
}

func oauthRefresh(ctx context.Context, tx pgx.Tx, orgID string, form url.Values) (string, error) {
	invalid := oauthFail("invalid_grant", "the refresh token is not valid")
	digest := sha256Hex(form.Get("refresh_token"))
	var deviceID string
	var clientID *string
	var live, used, replay bool
	err := tx.QueryRow(ctx, `
		select d.id::text, d.oauth_client_id,
		       t.expires_at > now() and d.revoked_at is null and u.disabled_at is null,
		       t.used_at is not null,
		       coalesce(t.used_at < now() - make_interval(secs => $3), false)
		from oauth_token t
		join app_device d on d.id = t.device_id and d.org_id = $1
		join app_user u on u.id = d.user_id
		where t.digest = $2 and t.kind = 'refresh'
		for update of t`, orgID, digest, oauthReplayGrace.Seconds()).Scan(&deviceID, &clientID, &live, &used, &replay)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", invalid
	}
	if err != nil {
		return "", err
	}
	if !live || clientID == nil || (form.Get("client_id") != "" && form.Get("client_id") != *clientID) {
		return "", invalid
	}
	if replay {
		_, err := tx.Exec(ctx, `update app_device set revoked_at = now() where id = $1 and revoked_at is null`, deviceID)
		return "", err
	}
	if used {
		return "", invalid
	}
	if _, err := tx.Exec(ctx, `update oauth_token set used_at = now() where digest = $1`, digest); err != nil {
		return "", err
	}
	_, err = tx.Exec(ctx, `delete from oauth_token where device_id = $1
		and (expires_at < now() or used_at < now() - interval '1 day')`, deviceID)
	return deviceID, err
}

func oauthIssue(ctx context.Context, tx pgx.Tx, deviceID string) (map[string]any, error) {
	accessSecret, err := randomURL(32)
	if err != nil {
		return nil, err
	}
	refresh, err := randomURL(32)
	if err != nil {
		return nil, err
	}
	access := oauthAccessPrefix + accessSecret
	if _, err := tx.Exec(ctx, `insert into oauth_token (digest, device_id, kind, expires_at) values
		($1, $3, 'access', now() + make_interval(secs => $4)),
		($2, $3, 'refresh', now() + make_interval(secs => $5))`,
		sha256Hex(access), sha256Hex(refresh), deviceID, oauthAccessTTL.Seconds(), oauthRefreshTTL.Seconds()); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `update app_device set last_used_at = now() where id = $1`, deviceID); err != nil {
		return nil, err
	}
	return map[string]any{
		"access_token":  access,
		"token_type":    "Bearer",
		"expires_in":    int(oauthAccessTTL.Seconds()),
		"refresh_token": refresh,
	}, nil
}

// oauthDevice returns the client and the person behind an OAuth access token.
func (g *Gate) oauthDevice(ctx context.Context, token string) (deviceID, userID string, err error) {
	if !oauthAccessToken.MatchString(token) {
		return "", "", nil
	}
	var stale bool
	err = g.DB.QueryRow(ctx, `
		select d.id, d.user_id, d.last_used_at < now() - make_interval(secs => $2)
		from oauth_token t
		join app_device d on d.id = t.device_id and d.revoked_at is null
		join app_user u on u.id = d.user_id and u.disabled_at is null
		where t.digest = $1 and t.kind = 'access' and t.expires_at > now()
		  and d.org_id = (select id from organization order by created_at, id limit 1)`,
		sha256Hex(token), lastUsedResolution).Scan(&deviceID, &userID, &stale)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	if stale {
		_, _ = g.DB.Exec(ctx, `update app_device set last_used_at = now() where id = $1`, deviceID)
	}
	return deviceID, userID, nil
}
