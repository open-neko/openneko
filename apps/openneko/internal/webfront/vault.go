package webfront

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/open-neko/neko/apps/openneko/internal/config"
)

// The vault holds a person's secrets for their bots: site logins, and items
// with named values such as an API key or a payment card. The server keeps
// each secret encrypted, and no route returns one.

const (
	vaultMaxItems      = 200
	vaultMaxLoginChars = 200
	vaultMaxSecret     = 1000
	vaultMaxFields     = 8
	vaultMaxLabelChars = 60
)

// vaultField is one named value of an item. The value is set only on the way
// into the vault.
type vaultField struct {
	Name   string `json:"name"`
	Label  string `json:"label"`
	Secret bool   `json:"secret"`
	Value  string `json:"value,omitempty"`
}

// vaultFields makes the fields of an item from their labels.
func vaultFields(secretLabels, plainLabels []string) []vaultField {
	var out []vaultField
	seen := map[string]bool{}
	add := func(labels []string, secret bool) {
		for _, label := range labels {
			label = strings.Join(strings.Fields(label), " ")
			name := strings.Trim(strings.Map(func(r rune) rune {
				switch {
				case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
					return r
				case r >= 'A' && r <= 'Z':
					return r + 'a' - 'A'
				}
				return '_'
			}, label), "_")
			if name == "" || len(label) > vaultMaxLabelChars || seen[name] {
				continue
			}
			seen[name] = true
			label = strings.ToUpper(label[:1]) + label[1:]
			out = append(out, vaultField{Name: name, Label: label, Secret: secret})
		}
	}
	add(plainLabels, false)
	add(secretLabels, true)
	return out
}

type vaultItem struct {
	ID        string `json:"id"`
	Site      string `json:"site"`
	Login     string `json:"login"`
	CreatedAt string `json:"createdAt"`
	// Fields are the named values of an item that is not a site login.
	Fields []vaultField `json:"fields,omitempty"`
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
	rows, err := a.DB.Query(ctx, `select id::text, site, login, created_at, fields from user_vault_item
		where org_id = $1 and user_id = $2 order by site, lower(login)`, orgID, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (vaultItem, error) {
		var it vaultItem
		var created time.Time
		var fields []byte
		if err := row.Scan(&it.ID, &it.Site, &it.Login, &created, &fields); err != nil {
			return it, err
		}
		it.CreatedAt = jsTime(created)
		return it, json.Unmarshal(fields, &it.Fields)
	})
}

var (
	errVaultFull = errors.New("vault full")
	errVaultSite = errors.New("vault site")
	// errVaultField: the item has no value with that name.
	errVaultField = errors.New("vault field")
)

// vaultSave stores one login. A second save for the same site and login
// replaces the password.
func (a *API) vaultSave(ctx context.Context, orgID, userID, site, login, secret string) (vaultItem, error) {
	return a.vaultStore(ctx, orgID, userID, site, login, secret, nil)
}

// vaultSaveFields stores one item with named values under a name. A second
// save for the same site and name replaces the values.
func (a *API) vaultSaveFields(ctx context.Context, orgID, userID, site, name string, fields []vaultField) (vaultItem, error) {
	if len(fields) == 0 || len(fields) > vaultMaxFields {
		return vaultItem{}, errVaultSite
	}
	values := map[string]string{}
	shape := make([]vaultField, len(fields))
	for i, f := range fields {
		if f.Name == "" || f.Value == "" || len(f.Value) > vaultMaxSecret {
			return vaultItem{}, errVaultSite
		}
		if _, twice := values[f.Name]; twice {
			return vaultItem{}, errVaultSite
		}
		values[f.Name] = f.Value
		shape[i] = vaultField{Name: f.Name, Label: f.Label, Secret: f.Secret}
	}
	secret, err := json.Marshal(values)
	if err != nil {
		return vaultItem{}, err
	}
	return a.vaultStore(ctx, orgID, userID, site, name, string(secret), shape)
}

func (a *API) vaultStore(ctx context.Context, orgID, userID, site, login, secret string, fields []vaultField) (vaultItem, error) {
	var it vaultItem
	site, login = vaultSite(site), strings.TrimSpace(login)
	if site == "" || login == "" || len(login) > vaultMaxLoginChars || secret == "" || (fields == nil && len(secret) > vaultMaxSecret) {
		return it, errVaultSite
	}
	shape := []byte("[]")
	if fields != nil {
		var err error
		if shape, err = json.Marshal(fields); err != nil {
			return it, err
		}
		it.Fields = fields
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
	err = a.DB.QueryRow(ctx, `insert into user_vault_item (org_id, user_id, site, login, secret, fields) values ($1, $2, $3, $4, $5, $6::jsonb)
		on conflict (org_id, user_id, site, lower(login)) do update set secret = excluded.secret, login = excluded.login,
			fields = excluded.fields, updated_at = now()
		returning id::text, site, login, created_at`, orgID, userID, site, login, sealed, string(shape)).Scan(&it.ID, &it.Site, &it.Login, &created)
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

// vaultValue opens one value of an item: a field of an item with named
// values, or "login" and "password" of a site login. Only the server's own
// typing into the person's browser calls it.
func (a *API) vaultValue(ctx context.Context, orgID, userID, itemID, field string) (site, value string, secret bool, err error) {
	var login, sealed string
	var shape []byte
	err = a.DB.QueryRow(ctx, `select site, login, secret, fields from user_vault_item where org_id = $1 and user_id = $2 and id = $3::uuid`,
		orgID, userID, itemID).Scan(&site, &login, &sealed, &shape)
	if err != nil {
		return "", "", false, err
	}
	var fields []vaultField
	if err := json.Unmarshal(shape, &fields); err != nil {
		return "", "", false, err
	}
	if len(fields) == 0 && field == "login" {
		return site, login, false, nil
	}
	opened, err := config.MaybeDecryptValue(a.SecretsDir, sealed)
	if err != nil {
		return "", "", false, err
	}
	if len(fields) == 0 {
		if field != "password" {
			return "", "", false, errVaultField
		}
		return site, opened, true, nil
	}
	values := map[string]string{}
	if err := json.Unmarshal([]byte(opened), &values); err != nil {
		return "", "", false, err
	}
	for _, f := range fields {
		if f.Name == field {
			return site, values[field], f.Secret, nil
		}
	}
	return "", "", false, errVaultField
}

// vaultItems is GET /api/v1/my/vault.
func (a *API) vaultItems(w http.ResponseWriter, r *http.Request) {
	orgID, userID, ok := a.personUser(w, r)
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
	orgID, userID, ok := a.personUser(w, r)
	if !ok {
		return
	}
	body, _ := readBody(r)
	text := func(name string) string {
		v, _ := field(body, name)
		s, _ := v.(string)
		return s
	}
	var it vaultItem
	var err error
	if raw, has := field(body, "fields"); has {
		var fields []vaultField
		list, _ := raw.([]any)
		for _, v := range list {
			m, _ := v.(map[string]any)
			label, _ := m["label"].(string)
			value, _ := m["value"].(string)
			secret, _ := m["secret"].(bool)
			labels := [][]string{{label}, nil}
			if !secret {
				labels = [][]string{nil, {label}}
			}
			made := vaultFields(labels[0], labels[1])
			if len(made) != 1 {
				fields = nil
				break
			}
			made[0].Value = value
			fields = append(fields, made[0])
		}
		it, err = a.vaultSaveFields(r.Context(), orgID, userID, text("site"), text("name"), fields)
	} else {
		it, err = a.vaultSave(r.Context(), orgID, userID, text("site"), text("login"), text("password"))
	}
	switch {
	case errors.Is(err, errVaultSite):
		sendError(w, http.StatusBadRequest, "Give the site, the name and a value for each field.")
	case errors.Is(err, errVaultFull):
		sendError(w, http.StatusConflict, "The vault is full. Remove a login first.")
	case err != nil:
		a.fail(w, r, err)
	default:
		sendJSON(w, http.StatusOK, map[string]any{"item": it})
	}
}

// vaultItemPatch is PATCH /api/v1/my/vault/{itemId}: the person changes the
// login name or the password of a site login.
func (a *API) vaultItemPatch(w http.ResponseWriter, r *http.Request) {
	orgID, userID, ok := a.personUser(w, r)
	if !ok {
		return
	}
	id := r.PathValue("itemId")
	if !isUUID(id) {
		sendError(w, http.StatusNotFound, "not found")
		return
	}
	body, _ := readBody(r)
	text := func(name string) *string {
		v, has := field(body, name)
		s, ok := v.(string)
		if !has || !ok {
			return nil
		}
		return &s
	}
	login, password := text("login"), text("password")
	var sealed *string
	if login != nil {
		*login = strings.TrimSpace(*login)
	}
	if (login == nil && password == nil) || (login != nil && (*login == "" || len(*login) > vaultMaxLoginChars)) ||
		(password != nil && (*password == "" || len(*password) > vaultMaxSecret)) {
		sendError(w, http.StatusBadRequest, "Give a login name or a password.")
		return
	}
	if password != nil {
		v, err := config.EncryptValue(a.SecretsDir, *password)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		sealed = &v
	}
	var it vaultItem
	var created time.Time
	err := a.DB.QueryRow(r.Context(), `update user_vault_item set login = coalesce($4, login), secret = coalesce($5, secret), updated_at = now()
		where org_id = $1 and user_id = $2 and id = $3::uuid and fields = '[]'::jsonb
		returning id::text, site, login, created_at`, orgID, userID, id, login, sealed).Scan(&it.ID, &it.Site, &it.Login, &created)
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		sendError(w, http.StatusNotFound, "not found")
	case errors.As(err, &pgErr) && pgErr.Code == "23505":
		sendError(w, http.StatusConflict, "The vault already holds this login name for the site.")
	case err != nil:
		a.fail(w, r, err)
	default:
		it.CreatedAt = jsTime(created)
		sendJSON(w, http.StatusOK, map[string]any{"item": it})
	}
}

// vaultItemDelete is DELETE /api/v1/my/vault/{itemId}.
func (a *API) vaultItemDelete(w http.ResponseWriter, r *http.Request) {
	orgID, userID, ok := a.personUser(w, r)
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
