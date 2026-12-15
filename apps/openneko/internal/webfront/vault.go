package webfront

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/open-neko/neko/apps/openneko/internal/config"
)

// The vault holds a person's site logins for their bots. The server keeps
// each password encrypted, and no route returns one.

const (
	vaultMaxItems      = 200
	vaultMaxLoginChars = 200
	vaultMaxSecret     = 1000
)

type vaultItem struct {
	ID        string `json:"id"`
	Site      string `json:"site"`
	Login     string `json:"login"`
	CreatedAt string `json:"createdAt"`
}

// vaultSite gives the host of a site that a person or a bot named: a full
// address or a bare host.
func vaultSite(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	host := strings.TrimSuffix(strings.TrimPrefix(u.Hostname(), "www."), ".")
	if host == "" || len(host) > 253 || strings.ContainsAny(host, " /\\@") {
		return ""
	}
	return host
}

// vaultSiteCovers is true when a page on host may get a login saved for site:
// the same host or a subdomain of it.
func vaultSiteCovers(site, host string) bool {
	host = strings.TrimPrefix(strings.ToLower(host), "www.")
	return site != "" && (host == site || strings.HasSuffix(host, "."+site))
}

func (a *API) vaultList(ctx context.Context, orgID, userID string) ([]vaultItem, error) {
	rows, err := a.DB.Query(ctx, `select id::text, site, login, created_at from user_vault_item
		where org_id = $1 and user_id = $2 order by site, lower(login)`, orgID, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (vaultItem, error) {
		var it vaultItem
		var created time.Time
		err := row.Scan(&it.ID, &it.Site, &it.Login, &created)
		it.CreatedAt = jsTime(created)
		return it, err
	})
}

var (
	errVaultFull = errors.New("vault full")
	errVaultSite = errors.New("vault site")
)

// vaultSave stores one login. A second save for the same site and login
// replaces the password.
func (a *API) vaultSave(ctx context.Context, orgID, userID, site, login, secret string) (vaultItem, error) {
	var it vaultItem
	site, login = vaultSite(site), strings.TrimSpace(login)
	if site == "" || login == "" || len(login) > vaultMaxLoginChars || secret == "" || len(secret) > vaultMaxSecret {
		return it, errVaultSite
	}
	sealed, err := config.EncryptValue(a.SecretsDir, secret)
	if err != nil {
		return it, err
	}
	var count int
	if err := a.DB.QueryRow(ctx, `select count(*) from user_vault_item where org_id = $1 and user_id = $2`, orgID, userID).Scan(&count); err != nil {
		return it, err
	}
	if count >= vaultMaxItems {
		return it, errVaultFull
	}
	var created time.Time
	err = a.DB.QueryRow(ctx, `insert into user_vault_item (org_id, user_id, site, login, secret) values ($1, $2, $3, $4, $5)
		on conflict (org_id, user_id, site, lower(login)) do update set secret = excluded.secret, login = excluded.login, updated_at = now()
		returning id::text, site, login, created_at`, orgID, userID, site, login, sealed).Scan(&it.ID, &it.Site, &it.Login, &created)
	it.CreatedAt = jsTime(created)
	return it, err
}

// vaultSecret opens one login of a person. Only the server's own typing into
// the person's browser calls it.
func (a *API) vaultSecret(ctx context.Context, orgID, userID, itemID string) (site, login, secret string, err error) {
	var sealed string
	err = a.DB.QueryRow(ctx, `select site, login, secret from user_vault_item where org_id = $1 and user_id = $2 and id = $3::uuid`,
		orgID, userID, itemID).Scan(&site, &login, &sealed)
	if err != nil {
		return "", "", "", err
	}
	secret, err = config.MaybeDecryptValue(a.SecretsDir, sealed)
	return site, login, secret, err
}

// vaultItems is GET /api/v1/my/vault.
func (a *API) vaultItems(w http.ResponseWriter, r *http.Request) {
	orgID, userID, ok := a.browserUser(w, r)
	if !ok {
		return
	}
	list, err := a.vaultList(r.Context(), orgID, userID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	sendJSON(w, http.StatusOK, map[string]any{"items": list})
}

// vaultItemCreate is POST /api/v1/my/vault.
func (a *API) vaultItemCreate(w http.ResponseWriter, r *http.Request) {
	orgID, userID, ok := a.browserUser(w, r)
	if !ok {
		return
	}
	body, _ := readBody(r)
	text := func(name string) string {
		v, _ := field(body, name)
		s, _ := v.(string)
		return s
	}
	it, err := a.vaultSave(r.Context(), orgID, userID, text("site"), text("login"), text("password"))
	switch {
	case errors.Is(err, errVaultSite):
		sendError(w, http.StatusBadRequest, "Give the site, the login name and the password.")
	case errors.Is(err, errVaultFull):
		sendError(w, http.StatusConflict, "The vault is full. Remove a login first.")
	case err != nil:
		a.fail(w, r, err)
	default:
		sendJSON(w, http.StatusOK, map[string]any{"item": it})
	}
}

// vaultItemDelete is DELETE /api/v1/my/vault/{itemId}.
func (a *API) vaultItemDelete(w http.ResponseWriter, r *http.Request) {
	orgID, userID, ok := a.browserUser(w, r)
	if !ok {
		return
	}
	id := r.PathValue("itemId")
	if !isUUID(id) {
		sendError(w, http.StatusNotFound, "not found")
		return
	}
	tag, err := a.DB.Exec(r.Context(), `delete from user_vault_item where org_id = $1 and user_id = $2 and id = $3::uuid`, orgID, userID, id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if tag.RowsAffected() == 0 {
		sendError(w, http.StatusNotFound, "not found")
		return
	}
	sendJSON(w, http.StatusOK, map[string]any{"ok": true})
}
