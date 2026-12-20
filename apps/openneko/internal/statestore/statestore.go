// Package statestore keeps the state of an install that must survive a new
// container: the secrets document in Postgres, and the files of the agent
// and DeepORG folders in a bucket. A laptop install uses none of it.
package statestore

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/open-neko/neko/apps/openneko/internal/config"
	"github.com/open-neko/neko/apps/openneko/internal/filestore"
	"github.com/open-neko/neko/apps/openneko/internal/secretenv"
	"github.com/open-neko/neko/apps/openneko/internal/secrets"
)

const (
	ModeEnv   = "OPENNEKO_STATE_STORE"
	BucketEnv = "OPENNEKO_STATE_BUCKET"
)

// Config is the state store of this process. Shared is false on a laptop.
type Config struct {
	Shared bool
	Bucket filestore.Config
}

// FromEnv reads OPENNEKO_STATE_STORE: empty or "local" keeps the state on
// the local disk; "shared" puts it in Postgres and OPENNEKO_STATE_BUCKET.
func FromEnv(getenv func(string) string) (Config, error) {
	switch v := strings.ToLower(strings.TrimSpace(getenv(ModeEnv))); v {
	case "", "local":
		return Config{}, nil
	case "shared":
	default:
		return Config{}, fmt.Errorf("%s must be local or shared, not %q", ModeEnv, v)
	}
	c := Config{Shared: true, Bucket: filestore.Config{
		Dir:         os.TempDir(),
		Bucket:      strings.TrimSpace(getenv(BucketEnv)),
		Endpoint:    strings.TrimSpace(getenv(BucketEnv + "_ENDPOINT")),
		Region:      strings.TrimSpace(getenv(BucketEnv + "_REGION")),
		AccessKeyID: strings.TrimSpace(secretenv.Get(BucketEnv + "_KEY_ID")),
		SecretKey:   strings.TrimSpace(secretenv.Get(BucketEnv + "_SECRET")),
		AWS: filestore.AWSLogin{KeyID: strings.TrimSpace(secretenv.Get("AWS_ACCESS_KEY_ID")),
			Secret: strings.TrimSpace(secretenv.Get("AWS_SECRET_ACCESS_KEY")), Session: strings.TrimSpace(secretenv.Get("AWS_SESSION_TOKEN"))},
	}}
	if c.Bucket.Bucket == "" {
		return Config{}, fmt.Errorf("%s=shared needs %s, the bucket for the shared files, for example s3://bucket/state", ModeEnv, BucketEnv)
	}
	return c, nil
}

// Shared is the open state store of a process in shared mode.
type Shared struct {
	Secrets *PGSecrets
	Files   filestore.Store
	Folders *Folders
}

// Open opens the bucket and checks that this process can read the secret
// key at each start. It changes nothing in the process.
func Open(ctx context.Context, c Config, pool *pgxpool.Pool, folders []Folder) (*Shared, error) {
	if !c.Shared {
		return nil, nil
	}
	if err := CheckKey(""); err != nil {
		return nil, err
	}
	store, err := filestore.Open(ctx, c.Bucket)
	if err != nil {
		return nil, err
	}
	if err := store.Check(ctx); err != nil {
		return nil, fmt.Errorf("the shared bucket does not answer: %w", err)
	}
	return &Shared{Secrets: &PGSecrets{Pool: pool}, Files: store, Folders: &Folders{Pool: pool, Store: store, List: folders}}, nil
}

// UseSecrets makes the shared store the secrets backend of this process.
func (s *Shared) UseSecrets() { secrets.Use(s.Secrets) }

// CheckKey refuses a start in which the install's secret key would be a
// new random key: the secrets that the shared store holds need the same key
// at each start.
func CheckKey(dir string) error {
	if supplied, err := config.SecretKeySupplied(dir); err != nil {
		return err
	} else if supplied {
		return nil
	}
	if _, err := os.Stat(filepath.Join(config.Dir(dir), "secret-key")); err == nil {
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return errors.New("the shared state store needs the install's secret key at each start: set OPENNEKO_SECRET_KEY from the platform's secret store")
}

// AllowLocalEnv lets an install that the database marks as shared start
// with the local store.
const AllowLocalEnv = "OPENNEKO_STATE_STORE_ALLOW_LOCAL"

const modeRow = "state_store"

// MarkShared records in the database that this install keeps its state in
// the shared stores.
func MarkShared(ctx context.Context, pool *pgxpool.Pool) error {
	_, err := pool.Exec(ctx, `insert into install_state (name, value) values ($1, '{"mode":"shared"}')
		on conflict (name) do update set value = excluded.value, updated_at = now()`, modeRow)
	return err
}

// ErrMarkedShared is the answer of CheckLocal when the database marks the
// install as shared.
var ErrMarkedShared = fmt.Errorf("this install keeps its saved settings and folders in the shared stores, but %s is not shared: set %s=shared and %s; to start with the local store anyway, set %s=true", ModeEnv, ModeEnv, BucketEnv, AllowLocalEnv)

// CheckLocal refuses a start with the local store when the database marks
// the install as shared, unless AllowLocalEnv is true. It returns
// ErrMarkedShared for that refusal, and another error when it cannot ask
// the database.
func CheckLocal(ctx context.Context, pool *pgxpool.Pool, getenv func(string) string) error {
	var mode string
	err := pool.QueryRow(ctx, `select coalesce(value->>'mode', '') from install_state where name = $1`, modeRow).Scan(&mode)
	var pgErr *pgconn.PgError
	if errors.Is(err, pgx.ErrNoRows) || (errors.As(err, &pgErr) && pgErr.Code == "42P01") || (err == nil && mode != "shared") {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the state store mode of this install: %w", err)
	}
	if strings.EqualFold(strings.TrimSpace(getenv(AllowLocalEnv)), "true") {
		return nil
	}
	return ErrMarkedShared
}

// LocalGuard runs CheckLocal until the database answers once, and keeps
// that answer. One check runs at a time; it waits at most localCheckTimeout
// for the database.
type LocalGuard struct {
	Pool    *pgxpool.Pool
	Getenv  func(string) string
	Refused func(error)

	mu       sync.Mutex
	answered bool
	refusal  error
	running  chan struct{}
	last     error
}

const localCheckTimeout = 3 * time.Second

// Check returns nil when the database allows the local store, the
// ErrMarkedShared refusal, or the error of a database that does not answer.
func (g *LocalGuard) Check(ctx context.Context) error {
	g.mu.Lock()
	if g.answered {
		defer g.mu.Unlock()
		return g.refusal
	}
	if wait := g.running; wait != nil {
		g.mu.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
			return ctx.Err()
		}
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.answered {
			return g.refusal
		}
		return g.last
	}
	done := make(chan struct{})
	g.running = done
	g.mu.Unlock()

	qctx, cancel := context.WithTimeout(ctx, localCheckTimeout)
	err := CheckLocal(qctx, g.Pool, g.Getenv)
	cancel()

	g.mu.Lock()
	g.running, g.last = nil, err
	refused := false
	if err == nil || errors.Is(err, ErrMarkedShared) {
		g.answered, g.refusal = true, err
		refused = err != nil
	}
	close(done)
	g.mu.Unlock()
	if refused && g.Refused != nil {
		g.Refused(err)
	}
	return err
}

// Check reads and unseals the saved settings.
func (p *PGSecrets) Check() error {
	if _, err := p.Load(""); err != nil {
		return fmt.Errorf("the saved settings in the database cannot be opened, so OpenNeko does not start: check that OPENNEKO_SECRET_KEY is the key that sealed them: %w", err)
	}
	return nil
}
