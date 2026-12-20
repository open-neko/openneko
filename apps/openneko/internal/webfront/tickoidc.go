package webfront

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	TickAudienceEnv = "OPENNEKO_TICK_OIDC_AUDIENCE"
	TickCallerEnv   = "OPENNEKO_TICK_OIDC_EMAIL"
	GoogleCertsURL  = "https://www.googleapis.com/oauth2/v3/certs"

	certsRefetchGap = time.Minute
	certsMaxAge     = time.Hour
	tokenSkew       = time.Minute
)

// TickIdentity checks a Google ID token on a tick call: Cloud Scheduler
// signs each call as one service account for one audience.
type TickIdentity struct {
	Audience string
	Email    string
	CertsURL string
	Client   *http.Client

	mu      sync.Mutex
	keys    map[string]*rsa.PublicKey
	fetched time.Time
}

// TickIdentityFromEnv is nil when OPENNEKO_TICK_OIDC_AUDIENCE is empty.
func TickIdentityFromEnv() (*TickIdentity, error) {
	audience := strings.TrimSpace(os.Getenv(TickAudienceEnv))
	if audience == "" {
		return nil, nil
	}
	email := strings.TrimSpace(os.Getenv(TickCallerEnv))
	if email == "" {
		return nil, fmt.Errorf("%s needs %s, the service account of the scheduler", TickAudienceEnv, TickCallerEnv)
	}
	return &TickIdentity{Audience: audience, Email: email, CertsURL: GoogleCertsURL}, nil
}

var errTickToken = errors.New("the ID token is not valid")

// Verify checks the signature, issuer, audience, time and caller of token.
func (v *TickIdentity) Verify(ctx context.Context, token string, now time.Time) error {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return errTickToken
	}
	var head struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := decodeSegment(parts[0], &head); err != nil || head.Alg != "RS256" || head.Kid == "" {
		return errTickToken
	}
	key, err := v.key(ctx, head.Kid, now)
	if err != nil {
		return err
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return errTickToken
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(key, crypto.SHA256, sum[:], sig) != nil {
		return errTickToken
	}
	var claims struct {
		Iss           string          `json:"iss"`
		Aud           json.RawMessage `json:"aud"`
		Exp           int64           `json:"exp"`
		Iat           int64           `json:"iat"`
		Email         string          `json:"email"`
		EmailVerified bool            `json:"email_verified"`
	}
	if err := decodeSegment(parts[1], &claims); err != nil {
		return errTickToken
	}
	if claims.Iss != "https://accounts.google.com" && claims.Iss != "accounts.google.com" {
		return errTickToken
	}
	var aud string
	if json.Unmarshal(claims.Aud, &aud) != nil || aud != v.Audience {
		return errTickToken
	}
	if now.After(time.Unix(claims.Exp, 0).Add(tokenSkew)) || now.Add(tokenSkew).Before(time.Unix(claims.Iat, 0)) {
		return errTickToken
	}
	if !claims.EmailVerified || !strings.EqualFold(claims.Email, v.Email) {
		return errTickToken
	}
	return nil
}

func decodeSegment(seg string, into any) error {
	raw, err := base64.RawURLEncoding.DecodeString(seg)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, into)
}

// key returns the signing key kid. The key list is read again after
// certsMaxAge, and for an unknown key at most once in certsRefetchGap.
func (v *TickIdentity) key(ctx context.Context, kid string, now time.Time) (*rsa.PublicKey, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	age := now.Sub(v.fetched)
	if !v.fetched.IsZero() && age >= 0 && age < certsMaxAge {
		if k := v.keys[kid]; k != nil {
			return k, nil
		}
		if age < certsRefetchGap {
			return nil, errTickToken
		}
	}
	keys, err := v.fetch(ctx)
	v.fetched = now
	if err != nil {
		v.keys = nil
		return nil, err
	}
	v.keys = keys
	if k := keys[kid]; k != nil {
		return k, nil
	}
	return nil, errTickToken
}

func (v *TickIdentity) fetch(ctx context.Context) (map[string]*rsa.PublicKey, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.CertsURL, nil)
	if err != nil {
		return nil, err
	}
	client := v.Client
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("the signing keys of the scheduler cannot be read: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the signing keys of the scheduler cannot be read: HTTP %d", res.StatusCode)
	}
	var set struct {
		Keys []struct {
			Kid string `json:"kid"`
			Kty string `json:"kty"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&set); err != nil {
		return nil, err
	}
	keys := map[string]*rsa.PublicKey{}
	for _, k := range set.Keys {
		if k.Kty != "RSA" || k.Kid == "" {
			continue
		}
		n, errN := base64.RawURLEncoding.DecodeString(k.N)
		e, errE := base64.RawURLEncoding.DecodeString(k.E)
		if errN != nil || errE != nil || len(e) == 0 || len(e) > 4 {
			continue
		}
		keys[k.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
	}
	return keys, nil
}
