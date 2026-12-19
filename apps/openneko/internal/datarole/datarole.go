// Package datarole lets core manage a DeepORG that runs as a service of its
// own. Core and the data service share OPENNEKO_DATA_SECRET. Each call
// proves the secret in both directions, and the secret never goes over the
// network.
package datarole

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/open-neko/neko/apps/openneko/internal/gjhost"
	"github.com/open-neko/neko/apps/openneko/internal/secretenv"
)

const (
	SecretEnv = "OPENNEKO_DATA_SECRET"
	StatePath = "/internal/data/state"

	timeHeader  = "X-OpenNeko-Data-Time"
	nonceHeader = "X-OpenNeko-Data-Nonce"
	proofHeader = "X-OpenNeko-Data-Proof"
	maxSkew     = 2 * time.Minute
	callTimeout = 5 * time.Second
)

// Secret is OPENNEKO_DATA_SECRET; empty on a laptop.
func Secret() string { return strings.TrimSpace(secretenv.Get(SecretEnv)) }

func sign(secret, side, stamp, nonce string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(side + "\n" + stamp + "\n" + nonce))
	return hex.EncodeToString(mac.Sum(nil))
}

type answer struct {
	Proof string          `json:"proof"`
	State json.RawMessage `json:"state"`
}

// Handler answers core's state call. It refuses a caller that does not
// prove the secret.
func Handler(secret string, state func() (gjhost.State, error)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "use POST", http.StatusMethodNotAllowed)
			return
		}
		stamp, nonce := r.Header.Get(timeHeader), r.Header.Get(nonceHeader)
		sec, err := strconv.ParseInt(stamp, 10, 64)
		fresh := err == nil && absDuration(time.Since(time.Unix(sec, 0))) <= maxSkew
		want := sign(secret, "core", stamp, nonce)
		if secret == "" || len(nonce) < 32 || !fresh || !hmac.Equal([]byte(want), []byte(r.Header.Get(proofHeader))) {
			http.Error(w, "the caller did not prove the data secret", http.StatusUnauthorized)
			return
		}
		out := answer{Proof: sign(secret, "data", stamp, nonce), State: json.RawMessage("null")}
		if st, err := state(); err == nil {
			out.State, _ = json.Marshal(st)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	})
}

// Client is core's side of the call.
type Client struct {
	URL    string
	Secret string
	HTTP   *http.Client
}

// ErrNotManaged is the answer of a service that does not prove the secret.
var ErrNotManaged = errors.New("the data service did not prove the data secret, so OpenNeko does not manage it")

// State proves the managed relation and returns the state of the DeepORG
// that the data service runs; ok is false when it reports none.
func (c Client) State(ctx context.Context) (gjhost.State, bool, error) {
	var st gjhost.State
	if c.Secret == "" || c.URL == "" {
		return st, false, errors.New("set " + SecretEnv + " and the address of the data service")
	}
	nb := make([]byte, 32)
	if _, err := rand.Read(nb); err != nil {
		return st, false, err
	}
	nonce, stamp := hex.EncodeToString(nb), strconv.FormatInt(time.Now().Unix(), 10)
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.URL, "/")+StatePath, nil)
	if err != nil {
		return st, false, err
	}
	req.Header.Set(timeHeader, stamp)
	req.Header.Set(nonceHeader, nonce)
	req.Header.Set(proofHeader, sign(c.Secret, "core", stamp, nonce))
	client := c.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		return st, false, fmt.Errorf("the data service does not answer: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return st, false, ErrNotManaged
	}
	var out answer
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&out); err != nil {
		return st, false, ErrNotManaged
	}
	if !hmac.Equal([]byte(out.Proof), []byte(sign(c.Secret, "data", stamp, nonce))) {
		return st, false, ErrNotManaged
	}
	if len(out.State) == 0 || string(out.State) == "null" {
		return st, false, nil
	}
	if err := json.Unmarshal(out.State, &st); err != nil {
		return st, false, err
	}
	return st, true, nil
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}
