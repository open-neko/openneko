package webfront

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/open-neko/neko/apps/openneko/internal/config"
	"github.com/open-neko/neko/apps/openneko/internal/packs"
)

const packEventsPath = "/api/v1/hooks/packs/"

type packKeyOut struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Rights     []string `json:"rights"`
	People     []string `json:"people"`
	ExpiresAt  *string  `json:"expiresAt"`
	CreatedAt  string   `json:"createdAt"`
	RotatedAt  *string  `json:"rotatedAt"`
	LastUsedAt *string  `json:"lastUsedAt"`
}

type packPersonOut struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

func timePtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := jsTime(*t)
	return &s
}

// packAccessFailure is a refusal that the administrator reads.
type packAccessFailure string

func (e packAccessFailure) Error() string { return string(e) }

func (a *API) sendPackAccessError(w http.ResponseWriter, r *http.Request, err error) {
	var refusal packAccessFailure
	if errors.As(err, &refusal) {
		sendError(w, http.StatusBadRequest, string(refusal))
		return
	}
	a.fail(w, r, err)
}

// installedService returns the service of an installed pack, or a refusal.
func (a *API) installedService(ctx context.Context, orgID, packID string) (*packs.Service, string, error) {
	var installed bool
	if err := a.DB.QueryRow(ctx, `select exists (select 1 from pack_install where org_id = $1 and pack_id = $2 and status <> 'removed')`,
		orgID, packID).Scan(&installed); err != nil {
		return nil, "", err
	}
	if !installed {
		return nil, "", packAccessFailure(fmt.Sprintf("pack %s is not installed", packID))
	}
	return a.packService(ctx, orgID, packID)
}

func (a *API) packKeys(ctx context.Context, orgID, packID string) ([]packKeyOut, error) {
	rows, err := a.DB.Query(ctx, `select k.id::text, k.name, k.rights,
		coalesce((select array_agg(p.user_id order by p.user_id) from pack_service_key_person p where p.key_id = k.id), '{}'),
		k.expires_at, k.created_at, k.rotated_at, k.last_used_at
		from pack_service_key k where k.org_id = $1 and k.pack_id = $2 and k.revoked_at is null order by k.created_at desc, k.id`, orgID, packID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (packKeyOut, error) {
		var k packKeyOut
		var created time.Time
		var expires, rotated, used *time.Time
		err := row.Scan(&k.ID, &k.Name, &k.Rights, &k.People, &expires, &created, &rotated, &used)
		k.CreatedAt, k.ExpiresAt, k.RotatedAt, k.LastUsedAt = jsTime(created), timePtr(expires), timePtr(rotated), timePtr(used)
		return k, err
	})
}

// packAccessPeople lists the people that a service may act for: each
// person who can sign in and is not an administrator.
func (a *API) packAccessPeople(ctx context.Context, orgID string) ([]packPersonOut, error) {
	rows, err := a.DB.Query(ctx, `select u.id, coalesce(nullif(u.name, ''), u.email, u.id), coalesce(u.email, '') from app_user u
		where u.org_id = $1 and u.disabled_at is null and not exists (
			select 1 from user_group g join user_group_membership m on m.group_id = g.id
			where g.org_id = $1 and g.slug = 'administrators' and m.user_id = u.id)
		order by 2, u.id`, orgID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (packPersonOut, error) {
		var p packPersonOut
		return p, row.Scan(&p.ID, &p.Name, &p.Email)
	})
}

// servePackAccess is GET /api/v1/admin/packs/{packId}/access.
func (a *API) servePackAccess(w http.ResponseWriter, r *http.Request, act actor, packID string) {
	ctx := r.Context()
	service, label, err := a.installedService(ctx, act.OrgID, packID)
	if err != nil {
		a.sendPackAccessError(w, r, err)
		return
	}
	out := map[string]any{"service": nil, "keys": []packKeyOut{}, "people": []packPersonOut{}}
	if service != nil {
		keys, err := a.packKeys(ctx, act.OrgID, packID)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		people, err := a.packAccessPeople(ctx, act.OrgID)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		out["service"] = map[string]any{"label": label, "rights": service.Access, "events": orEmpty(service.Events)}
		out["keys"], out["people"] = keys, people
		out["endpoint"] = a.publicBaseURL(r) + doorPath
		if slices.Contains(service.Access, packs.RightSendEvents) {
			out["eventsEndpoint"] = a.publicBaseURL(r) + packEventsPath + packID
		}
	}
	sendJSON(w, http.StatusOK, out)
}

func orEmpty(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

func bodyStrings(body *jsObj, name string) ([]string, bool) {
	v, has := body.vals[name]
	if !has || v == nil {
		return nil, false
	}
	var out []string
	for _, item := range jsArray(v) {
		if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
			out = append(out, strings.TrimSpace(s))
		}
	}
	return out, true
}

// resolvePackPeople turns ids or emails into the ids of people that a
// service may act for.
func (a *API) resolvePackPeople(ctx context.Context, orgID string, names []string) ([]string, error) {
	var ids []string
	for _, who := range names {
		var id string
		var enabled bool
		err := a.DB.QueryRow(ctx, `select id, disabled_at is null from app_user where org_id = $1 and (id = $2 or lower(email) = lower($2))
			order by id = $2 desc limit 1`, orgID, who).Scan(&id, &enabled)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && !enabled {
			return nil, packAccessFailure(who + " is not a person who can sign in to this OpenNeko")
		}
		if err != nil {
			return nil, err
		}
		role, err := a.role(ctx, orgID, id)
		if err != nil {
			return nil, err
		}
		if role == "admin" {
			return nil, packAccessFailure(who + " is an administrator. A service cannot act for an administrator")
		}
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func setPackKeyPeople(ctx context.Context, tx pgx.Tx, keyID string, people []string) error {
	if _, err := tx.Exec(ctx, `delete from pack_service_key_person where key_id = $1 and user_id <> all($2::text[])`, keyID, people); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `insert into pack_service_key_person (key_id, user_id) select $1, unnest($2::text[]) on conflict do nothing`, keyID, people)
	return err
}

// newPackToken makes an access key. OpenNeko keeps its prefix and digest.
func newPackToken() (token, prefix, verifier string, err error) {
	fingerprint := make([]byte, 6)
	if _, err = rand.Read(fingerprint); err != nil {
		return
	}
	secret, err := randomURL(32)
	if err != nil {
		return
	}
	prefix = "onk_pak_" + hex.EncodeToString(fingerprint)
	token = prefix + "_" + secret
	sum := sha256.Sum256([]byte(token))
	return token, prefix, hex.EncodeToString(sum[:]), nil
}

// packEventSecret is the signing secret of a key's events. It comes from the
// install's secret key and the key's digest, so OpenNeko stores no copy and
// a new key gets a new secret.
func (a *API) packEventSecret(keyID, verifier string) ([]byte, error) {
	root, err := config.SigningSecret(a.SecretsDir, "pack-events:v1")
	if err != nil {
		return nil, err
	}
	mac := hmac.New(sha256.New, root)
	mac.Write([]byte(keyID + ":" + verifier))
	return []byte(hex.EncodeToString(mac.Sum(nil))), nil
}

func parsePackExpiry(raw string) (*time.Time, error) {
	if raw == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		if t, err = time.Parse(time.DateOnly, raw); err != nil {
			return nil, packAccessFailure("write the end date as a date, such as 2027-01-31")
		}
	}
	if !t.After(time.Now()) {
		return nil, packAccessFailure("the end date must be in the future")
	}
	return &t, nil
}

// servePackAccessWrite is POST /api/v1/admin/packs/{packId}/access. The
// answer holds a new key and its signing secret once.
func (a *API) servePackAccessWrite(w http.ResponseWriter, r *http.Request, act actor, packID string, body *jsObj) {
	ctx := r.Context()
	service, _, err := a.installedService(ctx, act.OrgID, packID)
	if err == nil && service == nil {
		err = packAccessFailure(fmt.Sprintf("pack %s has no outside service", packID))
	}
	if err != nil {
		a.sendPackAccessError(w, r, err)
		return
	}
	op := jsStringOrEmpty(body.vals["op"])
	keyID := jsStringOrEmpty(body.vals["keyId"])
	if op != "create" && !isUUID(keyID) {
		if op == "rotate" || op == "revoke" || op == "people" {
			sendError(w, http.StatusNotFound, "access key not found")
		} else {
			sendError(w, http.StatusBadRequest, "op must be create, rotate, revoke or people")
		}
		return
	}
	audit := func(event string, payload map[string]any) {
		payload["packId"] = packID
		if act.UserID != "" {
			payload["userId"] = act.UserID
		}
		a.recordAudit(ctx, auditEvent{OrgID: act.OrgID, EntityKind: "pack_service_key", EntityID: keyID, Event: event, Payload: payload})
	}
	switch op {
	case "create", "rotate":
		token, prefix, verifier, err := newPackToken()
		var rights []string
		if err == nil && op == "create" {
			err = a.createPackKey(ctx, act, packID, service, body, prefix, verifier, &keyID, &rights)
		} else if err == nil {
			err = a.DB.QueryRow(ctx, `update pack_service_key set token_prefix = $4, token_verifier = $5, rotated_at = now()
				where org_id = $1 and pack_id = $2 and id = $3 and revoked_at is null returning rights`,
				act.OrgID, packID, keyID, prefix, verifier).Scan(&rights)
		}
		if errors.Is(err, pgx.ErrNoRows) {
			sendError(w, http.StatusNotFound, "access key not found")
			return
		}
		if err != nil {
			a.sendPackAccessError(w, r, err)
			return
		}
		out := map[string]any{"token": token, "endpoint": a.publicBaseURL(r) + doorPath}
		if slices.Contains(rights, packs.RightSendEvents) {
			secret, err := a.packEventSecret(keyID, verifier)
			if err != nil {
				a.fail(w, r, err)
				return
			}
			out["signingSecret"] = string(secret)
			out["eventsEndpoint"] = a.publicBaseURL(r) + packEventsPath + packID
		}
		if out["key"], err = a.packKeyByID(ctx, act.OrgID, packID, keyID); err != nil {
			a.fail(w, r, err)
			return
		}
		audit("pack_key:"+map[string]string{"create": "created", "rotate": "rotated"}[op], map[string]any{"rights": anyList(rights)})
		w.Header().Set("Cache-Control", "no-store")
		sendJSON(w, http.StatusOK, out)
	case "revoke":
		tag, err := a.DB.Exec(ctx, `update pack_service_key set revoked_at = now(), revoked_by_user_id = $4
			where org_id = $1 and pack_id = $2 and id = $3 and revoked_at is null`, act.OrgID, packID, keyID, nullable(act.UserID))
		if err != nil {
			a.fail(w, r, err)
			return
		}
		if tag.RowsAffected() == 0 {
			sendError(w, http.StatusNotFound, "access key not found")
			return
		}
		audit("pack_key:revoked", map[string]any{})
		sendJSON(w, http.StatusOK, map[string]any{"ok": true})
	case "people":
		names, _ := bodyStrings(body, "people")
		people, err := a.resolvePackPeople(ctx, act.OrgID, names)
		if err != nil {
			a.sendPackAccessError(w, r, err)
			return
		}
		err = pgx.BeginFunc(ctx, a.DB, func(tx pgx.Tx) error {
			var live bool
			if err := tx.QueryRow(ctx, `select exists (select 1 from pack_service_key where org_id = $1 and pack_id = $2 and id = $3 and revoked_at is null)`,
				act.OrgID, packID, keyID).Scan(&live); err != nil {
				return err
			}
			if !live {
				return errPackKeyGone
			}
			return setPackKeyPeople(ctx, tx, keyID, orEmpty(people))
		})
		if errors.Is(err, errPackKeyGone) {
			sendError(w, http.StatusNotFound, "access key not found")
			return
		}
		if err != nil {
			a.fail(w, r, err)
			return
		}
		audit("pack_key:people_changed", map[string]any{"people": anyList(people)})
		k, err := a.packKeyByID(ctx, act.OrgID, packID, keyID)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		sendJSON(w, http.StatusOK, map[string]any{"key": k})
	default:
		sendError(w, http.StatusBadRequest, "op must be create, rotate, revoke or people")
	}
}

var errPackKeyGone = errors.New("access key not found")

func (a *API) packKeyByID(ctx context.Context, orgID, packID, keyID string) (*packKeyOut, error) {
	keys, err := a.packKeys(ctx, orgID, packID)
	for _, k := range keys {
		if k.ID == keyID {
			return &k, err
		}
	}
	return nil, err
}

func (a *API) createPackKey(ctx context.Context, act actor, packID string, service *packs.Service, body *jsObj, prefix, verifier string, keyID *string, rights *[]string) error {
	name := strings.TrimSpace(jsStringOrEmpty(body.vals["name"]))
	if name == "" {
		name = "Access key"
	}
	if len([]rune(name)) > 80 {
		return packAccessFailure("the key name can have 80 characters or fewer")
	}
	asked, has := bodyStrings(body, "rights")
	if !has {
		asked = service.Access
	}
	var held []string
	for _, right := range asked {
		if !slices.Contains(service.Access, right) {
			return packAccessFailure(fmt.Sprintf("the pack does not ask for the right %s. It asks for %s", right, strings.Join(service.Access, ", ")))
		}
		if !slices.Contains(held, right) {
			held = append(held, right)
		}
	}
	if len(held) == 0 {
		return packAccessFailure("choose at least one right for the key")
	}
	expires, err := parsePackExpiry(strings.TrimSpace(jsStringOrEmpty(body.vals["expiresAt"])))
	if err != nil {
		return err
	}
	names, _ := bodyStrings(body, "people")
	people, err := a.resolvePackPeople(ctx, act.OrgID, names)
	if err != nil {
		return err
	}
	*rights = held
	return pgx.BeginFunc(ctx, a.DB, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `insert into pack_service_key (org_id, pack_id, pack_install_id, name, token_prefix, token_verifier, rights, expires_at, created_by_user_id)
			select $1, $2, i.id, $3, $4, $5, $6, $7, $8 from pack_install i where i.org_id = $1 and i.pack_id = $2 and i.status <> 'removed'
			returning id::text`,
			act.OrgID, packID, name, prefix, verifier, held, expires, nullable(act.UserID)).Scan(keyID); err != nil {
			return err
		}
		return setPackKeyPeople(ctx, tx, *keyID, orEmpty(people))
	})
}
