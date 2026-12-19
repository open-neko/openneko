package webfront

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

type fakeGoogle struct {
	key     *rsa.PrivateKey
	fetches atomic.Int32
	down    atomic.Bool
	certs   *httptest.Server
}

func newFakeGoogle(t *testing.T) *fakeGoogle {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	g := &fakeGoogle{key: key}
	g.certs = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		g.fetches.Add(1)
		if g.down.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{ //nolint:errcheck
			"kid": "k1", "kty": "RSA", "alg": "RS256",
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
		}}})
	}))
	t.Cleanup(g.certs.Close)
	return g
}

func (g *fakeGoogle) sign(t *testing.T, kid string, claims map[string]any) string {
	t.Helper()
	enc := func(v any) string {
		raw, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(raw)
	}
	body := enc(map[string]string{"alg": "RS256", "kid": kid, "typ": "JWT"}) + "." + enc(claims)
	sum := sha256.Sum256([]byte(body))
	sig, err := rsa.SignPKCS1v15(rand.Reader, g.key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return body + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestTickIdentityChecksTheSchedulerToken(t *testing.T) {
	g := newFakeGoogle(t)
	now := time.Unix(1_800_000_000, 0)
	id := &TickIdentity{Audience: "https://web.example/internal/tick", Email: "tick@p.iam.gserviceaccount.com", CertsURL: g.certs.URL}
	good := func() map[string]any {
		return map[string]any{
			"iss": "https://accounts.google.com", "aud": id.Audience, "email": id.Email, "email_verified": true,
			"iat": now.Add(-time.Minute).Unix(), "exp": now.Add(time.Hour).Unix(),
		}
	}
	if err := id.Verify(context.Background(), g.sign(t, "k1", good()), now); err != nil {
		t.Fatalf("a good token: %v", err)
	}
	for name, change := range map[string]func(map[string]any){
		"another audience": func(c map[string]any) { c["aud"] = "https://other.example" },
		"another issuer":   func(c map[string]any) { c["iss"] = "https://evil.example" },
		"another caller":   func(c map[string]any) { c["email"] = "someone@p.iam.gserviceaccount.com" },
		"unverified email": func(c map[string]any) { c["email_verified"] = false },
		"expired":          func(c map[string]any) { c["exp"] = now.Add(-2 * time.Minute).Unix() },
		"from the future":  func(c map[string]any) { c["iat"] = now.Add(2 * time.Minute).Unix() },
	} {
		c := good()
		change(c)
		if err := id.Verify(context.Background(), g.sign(t, "k1", c), now); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	tampered := g.sign(t, "k1", good())
	tampered = tampered[:len(tampered)-4] + "AAAA"
	if err := id.Verify(context.Background(), tampered, now); err == nil {
		t.Error("a changed signature: accepted")
	}
	before := g.fetches.Load()
	for range 3 {
		if err := id.Verify(context.Background(), g.sign(t, "unknown", good()), now); err == nil {
			t.Error("an unknown key: accepted")
		}
	}
	if got := g.fetches.Load() - before; got > 1 {
		t.Errorf("unknown keys read the key list %d times in a minute, want at most 1", got)
	}
}

func TestTickAcceptsTheSchedulerTokenOrTheSharedToken(t *testing.T) {
	g := newFakeGoogle(t)
	now := time.Now()
	id := &TickIdentity{Audience: "https://web.example/internal/tick", Email: "tick@p.iam.gserviceaccount.com", CertsURL: g.certs.URL}
	token := g.sign(t, "k1", map[string]any{
		"iss": "https://accounts.google.com", "aud": id.Audience, "email": id.Email, "email_verified": true,
		"iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
	})
	call := func(h *Wake, auth string) bool {
		r := httptest.NewRequest(http.MethodPost, TickPath, nil)
		r.Header.Set("Authorization", auth)
		return h.authorized(r)
	}
	if !call(&Wake{Identity: id}, "Bearer "+token) {
		t.Error("the scheduler token was refused")
	}
	if call(&Wake{Identity: id}, "Bearer shared") || call(&Wake{}, "Bearer "+token) {
		t.Error("a token was accepted without its check")
	}
	if !call(&Wake{Token: "shared", Identity: id}, "Bearer shared") {
		t.Error("the shared token was refused")
	}
}

func TestTickIdentityFromEnv(t *testing.T) {
	t.Setenv(TickAudienceEnv, "")
	if id, err := TickIdentityFromEnv(); id != nil || err != nil {
		t.Fatalf("no audience = %v %v, want nothing", id, err)
	}
	t.Setenv(TickAudienceEnv, "https://web.example/internal/tick")
	t.Setenv(TickCallerEnv, "")
	if _, err := TickIdentityFromEnv(); err == nil {
		t.Fatal("an audience with no caller was accepted")
	}
}

func TestTickIdentityReadsTheKeysAgainAfterAnHour(t *testing.T) {
	g := newFakeGoogle(t)
	start := time.Unix(1_800_000_000, 0)
	id := &TickIdentity{Audience: "https://web.example/internal/tick", Email: "tick@p.iam.gserviceaccount.com", CertsURL: g.certs.URL}
	verify := func(now time.Time) error {
		return id.Verify(context.Background(), g.sign(t, "k1", map[string]any{
			"iss": "https://accounts.google.com", "aud": id.Audience, "email": id.Email, "email_verified": true,
			"iat": now.Add(-time.Minute).Unix(), "exp": now.Add(time.Hour).Unix(),
		}), now)
	}
	if err := verify(start); err != nil {
		t.Fatal(err)
	}
	if err := verify(start.Add(30 * time.Minute)); err != nil || g.fetches.Load() != 1 {
		t.Fatalf("within the hour: %v, %d reads", err, g.fetches.Load())
	}
	if err := verify(start.Add(61 * time.Minute)); err != nil || g.fetches.Load() != 2 {
		t.Fatalf("after the hour: %v, %d reads", err, g.fetches.Load())
	}
	g.down.Store(true)
	if err := verify(start.Add(122 * time.Minute)); err == nil {
		t.Fatal("old keys were used after a failed read")
	}
}
