package webfront

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

type doorTokenOut struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	CreatedAt  string `json:"createdAt"`
	LastUsedAt string `json:"lastUsedAt"`
}

// browserUser returns the person behind a browser session. A caller that
// holds a token cannot make or remove tokens.
func (a *API) browserUser(w http.ResponseWriter, r *http.Request) (orgID, userID string, ok bool) {
	ctx := r.Context()
	deviceID, _, err := a.Gate.Device(ctx, r.Header.Get("Authorization"))
	if err != nil {
		a.fail(w, r, err)
		return "", "", false
	}
	if deviceID != "" {
		sendError(w, http.StatusForbidden, "manage tokens from a browser")
		return "", "", false
	}
	orgID, err = a.OrgID(ctx)
	if err != nil {
		a.fail(w, r, err)
		return "", "", false
	}
	u, err := a.currentUser(ctx, r, orgID)
	if err != nil {
		a.fail(w, r, err)
		return "", "", false
	}
	if u == nil {
		sendError(w, http.StatusUnauthorized, "sign in first")
		return "", "", false
	}
	return orgID, u.ID, true
}

// personUser returns the person behind a browser session or behind a token
// of the person's own app. A door token is for a script: it gets no vault
// and no computer.
func (a *API) personUser(w http.ResponseWriter, r *http.Request) (orgID, userID string, ok bool) {
	ctx := r.Context()
	deviceID, deviceUser, err := a.Gate.Device(ctx, r.Header.Get("Authorization"))
	if err != nil {
		a.fail(w, r, err)
		return "", "", false
	}
	if deviceID == "" {
		return a.browserUser(w, r)
	}
	var kind string
	if err := a.DB.QueryRow(ctx, `select org_id, kind from app_device where id = $1`, deviceID).Scan(&orgID, &kind); err != nil {
		a.fail(w, r, err)
		return "", "", false
	}
	if kind != "app" {
		sendError(w, http.StatusForbidden, "this token is for a script; sign in with the app or a browser")
		return "", "", false
	}
	return orgID, deviceUser, true
}

// doorTokens is GET /api/v1/my/door-tokens: the person's live tokens.
func (a *API) doorTokens(w http.ResponseWriter, r *http.Request) {
	orgID, userID, ok := a.browserUser(w, r)
	if !ok {
		return
	}
	rows, err := a.DB.Query(r.Context(), `select id::text, name, created_at, last_used_at from app_device
		where org_id = $1 and user_id = $2 and revoked_at is null order by created_at desc`, orgID, userID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (doorTokenOut, error) {
		var t doorTokenOut
		var created, used time.Time
		err := row.Scan(&t.ID, &t.Name, &created, &used)
		t.CreatedAt, t.LastUsedAt = jsTime(created), jsTime(used)
		return t, err
	})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	sendJSON(w, http.StatusOK, map[string]any{"tokens": out, "endpoint": a.publicBaseURL(r) + doorPath})
}

// doorTokenCreate is POST /api/v1/my/door-tokens. The answer holds the token
// once; the server keeps only its digest.
func (a *API) doorTokenCreate(w http.ResponseWriter, r *http.Request) {
	orgID, userID, ok := a.browserUser(w, r)
	if !ok {
		return
	}
	body, _ := readBody(r)
	rawName, _ := field(body, "name")
	name := normalizeDeviceName(rawName)
	fingerprint := make([]byte, 6)
	if _, err := rand.Read(fingerprint); err != nil {
		a.fail(w, r, err)
		return
	}
	secret, err := randomURL(32)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	prefix := "onk_dev_" + hex.EncodeToString(fingerprint)
	token := prefix + "_" + secret
	sum := sha256.Sum256([]byte(token))
	var id string
	if err := a.DB.QueryRow(r.Context(), `insert into app_device (org_id, user_id, name, token_prefix, token_verifier)
		values ($1, $2, $3, $4, $5) returning id::text`, orgID, userID, name, prefix, hex.EncodeToString(sum[:])).Scan(&id); err != nil {
		a.fail(w, r, err)
		return
	}
	a.recordAudit(r.Context(), auditEvent{OrgID: orgID, EntityKind: "device", EntityID: id, Event: "token_created",
		Payload: map[string]any{"userId": userID, "deviceName": name}})
	w.Header().Set("Cache-Control", "no-store")
	sendJSON(w, http.StatusOK, map[string]string{"id": id, "name": name, "token": token, "endpoint": a.publicBaseURL(r) + doorPath})
}

// doorTokenDelete is DELETE /api/v1/my/door-tokens/{deviceId}.
func (a *API) doorTokenDelete(w http.ResponseWriter, r *http.Request) {
	orgID, userID, ok := a.browserUser(w, r)
	if !ok {
		return
	}
	deviceID := r.PathValue("deviceId")
	if !isUUID(deviceID) {
		sendError(w, http.StatusNotFound, "Token not found")
		return
	}
	var name string
	err := a.DB.QueryRow(r.Context(), `update app_device set revoked_at = now(), revoked_by_user_id = $3
		where org_id = $1 and id = $2 and user_id = $3 and revoked_at is null returning name`, orgID, deviceID, userID).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		sendError(w, http.StatusNotFound, "Token not found")
		return
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.recordAudit(r.Context(), auditEvent{OrgID: orgID, EntityKind: "device", EntityID: deviceID, Event: "signed_out",
		Payload: map[string]any{"userId": userID, "deviceName": name}})
	sendJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
