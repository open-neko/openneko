package statestore

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/open-neko/neko/apps/openneko/internal/config"
	"github.com/open-neko/neko/apps/openneko/internal/secrets"
)

const (
	secretsName    = "secrets"
	secretsTimeout = 30 * time.Second
)

// PGSecrets keeps the secrets document in one Postgres row, sealed as a
// whole with the install's secret key. The values inside stay sealed one
// by one as in secrets.json. A row lock keeps two writers apart.
type PGSecrets struct {
	Pool *pgxpool.Pool
}

func (p *PGSecrets) Load(dir string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), secretsTimeout)
	defer cancel()
	var body string
	err := p.Pool.QueryRow(ctx, `select body from state_secret where name = $1`, secretsName).Scan(&body)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the saved settings from the database: %w", err)
	}
	return unseal(dir, body)
}

func (p *PGSecrets) Update(dir string, change func([]byte) ([]byte, error)) error {
	ctx, cancel := context.WithTimeout(context.Background(), secretsTimeout)
	defer cancel()
	return pgx.BeginFunc(ctx, p.Pool, func(tx pgx.Tx) error { return updateTx(ctx, tx, dir, change) })
}

func updateTx(ctx context.Context, tx pgx.Tx, dir string, change func([]byte) ([]byte, error)) error {
	if _, err := tx.Exec(ctx, `insert into state_secret (name) values ($1) on conflict (name) do nothing`, secretsName); err != nil {
		return err
	}
	var body string
	if err := tx.QueryRow(ctx, `select body from state_secret where name = $1 for update`, secretsName).Scan(&body); err != nil {
		return err
	}
	current, err := unseal(dir, body)
	if err != nil {
		return err
	}
	next, err := change(current)
	if err != nil || next == nil {
		return err
	}
	sealed, err := config.EncryptValue(dir, string(next))
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `update state_secret set body = $2, version = version + 1, updated_at = now() where name = $1`, secretsName, sealed)
	return err
}

func (p *PGSecrets) Stamp(string) string {
	ctx, cancel := context.WithTimeout(context.Background(), secretsTimeout)
	defer cancel()
	var version int64
	if err := p.Pool.QueryRow(ctx, `select version from state_secret where name = $1`, secretsName).Scan(&version); err != nil {
		return ""
	}
	return strconv.FormatInt(version, 10)
}

func unseal(dir, body string) ([]byte, error) {
	if body == "" {
		return nil, nil
	}
	if !config.IsEncrypted(body) {
		return nil, errors.New("the saved settings in the database are not sealed; OpenNeko does not read them")
	}
	plain, err := config.MaybeDecryptValue(dir, body)
	if err != nil {
		return nil, fmt.Errorf("the saved settings in the database: %w", err)
	}
	return []byte(plain), nil
}

// ErrSettingsNotEmpty stops AcceptEmpty when the saved settings hold values.
var ErrSettingsNotEmpty = errors.New("the saved settings in the database are not empty, so nothing changed")

// AcceptEmpty records that the empty saved settings are empty on purpose.
// Sign-in is then off, and the gate answers again in place of refusing
// every request.
func (p *PGSecrets) AcceptEmpty(dir string, now time.Time) error {
	return secrets.ChangeVia(p, dir, func(s secrets.Store) (secrets.Store, error) {
		if len(s) != 0 {
			return nil, ErrSettingsNotEmpty
		}
		cleared, err := secrets.Set(secrets.Store{}, signInSection, "CLEARED_AT", now.UTC().Format(time.RFC3339))
		if err != nil {
			return nil, err
		}
		return secrets.Set(cleared, signInSection, signInChangedKey, now.UTC().Format(time.RFC3339Nano))
	})
}
