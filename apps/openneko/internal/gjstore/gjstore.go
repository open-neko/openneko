// Package gjstore is the one place that writes the customer DeepORG
// configuration. The configuration is a YAML document in DeepORG's store,
// in OpenNeko's own Postgres.
package gjstore

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/fnv"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/dosco/graphjin/serv/v3"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/open-neko/neko/apps/openneko/internal/config"
	"github.com/open-neko/neko/apps/openneko/internal/db"
	"github.com/open-neko/neko/apps/openneko/internal/gjconfig"
	"github.com/open-neko/neko/apps/openneko/internal/gjhost"
)

const (
	RoleLabel = "openneko-graphjin-store-role:v1"
	SealLabel = "openneko-graphjin-store-seal:v1"
)

// Login is what a process needs to read and write the store.
type Login struct{ URL, SealKey string }

// RolePassword is the password of the store's database role. It comes from
// the install's secret-key, so no file holds it.
func RolePassword(configDir string) (string, error) {
	pw, err := config.SigningSecret(configDir, RoleLabel)
	return hex.EncodeToString(pw), err
}

// LoginFor derives the store login from the main database login and the
// secret-key in configDir.
func LoginFor(admin db.ConnConfig, configDir, database string) (Login, error) {
	password, err := RolePassword(configDir)
	if err != nil {
		return Login{}, err
	}
	u, err := RoleURL(admin, db.GraphjinStoreRole(database), password)
	if err != nil {
		return Login{}, err
	}
	seal, err := config.SigningSecret(configDir, SealLabel)
	if err != nil {
		return Login{}, err
	}
	return Login{URL: u, SealKey: hex.EncodeToString(seal)}, nil
}

// RoleURL is the URL of the main database for another role.
func RoleURL(c db.ConnConfig, user, password string) (string, error) {
	if c.URL != "" {
		u, err := url.Parse(c.URL)
		if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
			return "", errors.New("the database URL must start with postgres:// or postgresql://")
		}
		u.User = url.UserPassword(user, password)
		return u.String(), nil
	}
	host, port, ssl, database := c.Host, c.Port, c.SSLMode, c.Database
	if host == "" {
		host = "localhost"
	}
	if port == 0 {
		port = 5432
	}
	if ssl == "" {
		ssl = "disable"
	}
	if database == "" {
		database = "neko"
	}
	u := url.URL{Scheme: "postgres", User: url.UserPassword(user, password), Host: host + ":" + strconv.Itoa(port),
		Path: "/" + database, RawQuery: url.Values{"sslmode": {ssl}}.Encode()}
	return u.String(), nil
}

// Store reads and writes the configuration document.
type Store struct {
	// DB is OpenNeko's database: the write lock and the history table.
	DB *pgxpool.Pool
	Login
	// JWTSecret is the fixed token secret; the check loads the document with it.
	JWTSecret string
	// ConfigDir holds the secret-key that encrypts the history; "" is the default folder.
	ConfigDir string
	// Dir is DeepORG's folder: spec files, saved queries and the state file.
	Dir string
	// Reloaded waits until the running DeepORG serves version. Nil skips the wait.
	Reloaded func(ctx context.Context, version string, since time.Time) error
	// ReadState reads the state of the running DeepORG; nil reads the state
	// file in Dir.
	ReadState func(ctx context.Context) (gjhost.State, error)
	// Loads checks a document in place of the DeepORG loader. Tests set it.
	Loads func(doc []byte) error
}

// Open derives the store login and the token secret for a process that
// holds the main database login and the secret-key.
func Open(ctx context.Context, pool *pgxpool.Pool, admin db.ConnConfig, configDir, dir, orgID string) (*Store, error) {
	var database string
	if err := pool.QueryRow(ctx, "select current_database()").Scan(&database); err != nil {
		return nil, err
	}
	login, err := LoginFor(admin, configDir, database)
	if err != nil {
		return nil, err
	}
	secret, err := gjconfig.SigningSecretB64(configDir, orgID)
	if err != nil {
		return nil, err
	}
	s := &Store{DB: pool, Login: login, JWTSecret: secret, ConfigDir: configDir, Dir: dir}
	s.Reloaded = s.waitForState
	return s, nil
}

// Read returns the document and its version. The version is
// gjhost.NoStoredConfig when the store holds no document.
func (s *Store) Read(ctx context.Context) ([]byte, string, error) {
	version, err := serv.StoredConfigVersion(ctx, s.URL)
	if err != nil {
		return nil, "", fmt.Errorf("read the DeepORG configuration: %w", err)
	}
	if version == gjhost.NoStoredConfig {
		return nil, version, nil
	}
	doc, err := serv.ReadStoredConfig(ctx, s.URL, s.SealKey)
	if err != nil {
		return nil, "", fmt.Errorf("read the DeepORG configuration: %w", err)
	}
	return []byte(doc), version, nil
}

// Check loads doc as DeepORG does at a start.
func (s *Store) Check(doc []byte) error {
	if s.Loads != nil {
		return s.Loads(doc)
	}
	return gjhost.CheckStored(string(doc), s.JWTSecret, s.Dir)
}

// Change is one edit of the document.
type Change struct {
	// Actor is the user id or the program that makes the change.
	Actor string
	// Reason says why, in a few words; the history shows it.
	Reason string
	// Edit returns the new document for the current one.
	Edit func(doc []byte) ([]byte, error)
	// Reload writes a new version when the document did not change, so that
	// DeepORG reads its folder again.
	Reload bool
}

// Applied is the result of a change.
type Applied struct {
	Version       string
	Before, After []byte
	// Changed is false when Edit returned the document as it was.
	Changed bool
}

// ErrReload is in the error of a change that DeepORG could not load. The
// old document is back in the store.
var ErrReload = errors.New("DeepORG did not load the new configuration")

// ErrPutBack is in the error of a change whose old document did not load
// again after a failed reload.
var ErrPutBack = errors.New("the old configuration could not be put back")

func lockKey() int64 {
	h := fnv.New64a()
	h.Write([]byte("openneko:graphjin-config"))
	return int64(h.Sum64())
}

// writeAttempts is how often Apply reads the document again when a writer
// outside OpenNeko's lock saved a version first.
const writeAttempts = 5

// Apply makes one change: lock, read, edit, check, write, wait for the
// reload. A failed reload puts the old document back. The lock orders the
// changes of OpenNeko's own processes. The write names the version it read,
// so a change that DeepORG itself saved in between is not lost.
func (s *Store) Apply(ctx context.Context, change Change) (Applied, error) {
	conn, err := s.DB.Acquire(ctx)
	if err != nil {
		return Applied{}, err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "select pg_advisory_lock($1)", lockKey()); err != nil {
		return Applied{}, err
	}
	defer func() {
		unlock, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_, _ = conn.Exec(unlock, "select pg_advisory_unlock($1)", lockKey())
	}()

	var before, after []byte
	var version string
	var since time.Time
	for attempt := 1; ; attempt++ {
		var read string
		if before, read, err = s.Read(ctx); err != nil {
			return Applied{}, err
		}
		if after, err = change.Edit(bytes.Clone(before)); err != nil {
			return Applied{}, err
		}
		if read != gjhost.NoStoredConfig && bytes.Equal(before, after) && !change.Reload {
			return Applied{Version: read, Before: before, After: after}, nil
		}
		if err := s.Check(after); err != nil {
			return Applied{}, fmt.Errorf("the new DeepORG configuration is not valid: %w", err)
		}
		since = time.Now()
		version, err = s.write(ctx, after, read, change.Actor, change.Reason)
		if err == nil {
			break
		}
		if !errors.Is(err, serv.ErrStoredConfigChanged) || attempt == writeAttempts {
			return Applied{}, err
		}
	}
	out := Applied{Version: version, Before: before, After: after, Changed: !bytes.Equal(before, after)}
	if s.Reloaded == nil {
		return out, nil
	}
	if err := s.Reloaded(ctx, version, since); err != nil {
		if before == nil {
			return Applied{}, fmt.Errorf("%w: %v", ErrReload, err)
		}
		back := context.WithoutCancel(ctx)
		since = time.Now()
		old, werr := s.write(back, before, version, change.Actor, "put back after a failed reload: "+change.Reason)
		if werr == nil {
			werr = s.Reloaded(back, old, since)
		}
		if werr != nil {
			return Applied{}, fmt.Errorf("%w: %v; %w: %v", ErrReload, err, ErrPutBack, werr)
		}
		return Applied{}, fmt.Errorf("%w: %v; the old configuration is back", ErrReload, err)
	}
	return out, nil
}

// write saves doc when the store still holds the version expected, and
// records the new version in the history.
func (s *Store) write(ctx context.Context, doc []byte, expected, actor, reason string) (string, error) {
	version, err := serv.WriteStoredConfigIfVersion(ctx, s.URL, s.SealKey, string(doc), expected)
	if err != nil {
		return "", fmt.Errorf("write the DeepORG configuration: %w", err)
	}
	sealed, err := config.EncryptValue(s.ConfigDir, string(doc))
	if err != nil {
		return "", err
	}
	if _, err := s.DB.Exec(ctx, `insert into graphjin_config_version (store_version, document, actor, reason) values ($1, $2, $3, $4)`,
		version, sealed, actor, reason); err != nil {
		return "", fmt.Errorf("record the DeepORG configuration version: %w", err)
	}
	return version, nil
}

// Version is one row of the history.
type Version struct {
	ID        int64
	Actor     string
	Reason    string
	CreatedAt time.Time
}

// History lists the versions, newest first.
func (s *Store) History(ctx context.Context, limit int) ([]Version, error) {
	rows, err := s.DB.Query(ctx, `select id, actor, reason, created_at from graphjin_config_version order by id desc limit $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Version
	for rows.Next() {
		var v Version
		if err := rows.Scan(&v.ID, &v.Actor, &v.Reason, &v.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// ErrNoVersion means the history holds no version with that id.
var ErrNoVersion = errors.New("no such configuration version")

// Document returns the document of one version and of the version before it.
func (s *Store) Document(ctx context.Context, id int64) (doc, previous []byte, err error) {
	rows, err := s.DB.Query(ctx, `select id, document from graphjin_config_version where id <= $1 order by id desc limit 2`, id)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var docs [][]byte
	first := true
	for rows.Next() {
		var rowID int64
		var sealed string
		if err := rows.Scan(&rowID, &sealed); err != nil {
			return nil, nil, err
		}
		if first && rowID != id {
			return nil, nil, ErrNoVersion
		}
		first = false
		plain, err := config.MaybeDecryptValue(s.ConfigDir, sealed)
		if err != nil {
			return nil, nil, err
		}
		docs = append(docs, []byte(plain))
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	if len(docs) == 0 {
		return nil, nil, ErrNoVersion
	}
	if len(docs) == 2 {
		previous = docs[1]
	}
	return docs[0], previous, nil
}

// Restore writes the document of an old version as the new one.
func (s *Store) Restore(ctx context.Context, actor string, id int64) (Applied, error) {
	doc, _, err := s.Document(ctx, id)
	if err != nil {
		return Applied{}, err
	}
	return s.Apply(ctx, Change{Actor: actor, Reason: fmt.Sprintf("restore version %d", id),
		Edit: func([]byte) ([]byte, error) { return doc, nil }})
}

// reloadLimit is how long a large configuration may take to start.
var reloadLimit = 10 * time.Minute

// waitForState reads the supervisor's state file until the running
// DeepORG serves version. A start that fails ends the wait.
func (s *Store) waitForState(ctx context.Context, version string, since time.Time) error {
	deadline := time.Now().Add(reloadLimit)
	for {
		st, err := s.state(ctx)
		switch {
		case err != nil:
		case st.State == gjhost.StateRunning && st.ConfigVersion == version:
			return nil
		case st.State == gjhost.StateStopped:
			return errors.New("DeepORG is stopped; start OpenNeko's serve process")
		case st.State == gjhost.StateRestarting && st.Since.After(since) && st.Reason != "" && !strings.Contains(st.Reason, gjhost.ChangedReason):
			return errors.New(st.Reason)
		}
		if time.Now().After(deadline) {
			if err != nil {
				return fmt.Errorf("DeepORG reports no state: %w", err)
			}
			return fmt.Errorf("DeepORG still serves configuration version %s after %s", st.ConfigVersion, reloadLimit)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func (s *Store) state(ctx context.Context) (gjhost.State, error) {
	if s.ReadState != nil {
		return s.ReadState(ctx)
	}
	return gjhost.ReadState(filepath.Join(s.Dir, "state"))
}
