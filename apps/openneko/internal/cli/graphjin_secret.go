package cli

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/open-neko/neko/apps/openneko/internal/db"
	"github.com/open-neko/neko/apps/openneko/internal/gjconfig"
	"github.com/open-neko/neko/apps/openneko/internal/gjhost"
	"github.com/open-neko/neko/apps/openneko/internal/gjstore"
)

// Same lock key as getOrgId() in @neko/db and the AdventureWorks seed.
const orgBootstrapLock = "select pg_advisory_xact_lock(hashtext('openneko.organization.bootstrap'))"

func bootstrapOrg(ctx context.Context, admin db.ConnConfig) (id string, created bool, err error) {
	conn, err := pgx.Connect(ctx, admin.DSN())
	if err != nil {
		return "", false, err
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		return "", false, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := tx.Exec(ctx, orgBootstrapLock); err != nil {
		return "", false, err
	}
	err = tx.QueryRow(ctx, "select id::text from organization order by created_at asc, id asc limit 1").Scan(&id)
	if err == pgx.ErrNoRows {
		id, err = newUUID()
		if err != nil {
			return "", false, err
		}
		if _, err := tx.Exec(ctx, "insert into organization (id, name) values ($1, $2)", id, "My Workspace"); err != nil {
			return "", false, err
		}
		created = true
	} else if err != nil {
		return "", false, err
	}
	return id, created, tx.Commit(ctx)
}

func newUUID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:]), nil
}

// prepareGraphjinStore makes sure that DeepORG's store holds the customer
// configuration. A config file from an earlier release moves into the
// store; a new install gets the seed. A later start adds the settings that
// a new release needs.
func prepareGraphjinStore(ctx context.Context, out io.Writer, admin db.ConnConfig, configDir, gjConfig, seed string) error {
	orgID, created, err := bootstrapOrg(ctx, admin)
	if err != nil {
		return fmt.Errorf("find or create the organization: %w", err)
	}
	if created {
		fmt.Fprintf(out, "created organization %s\n", orgID)
	}
	if gjConfig == "" {
		return nil
	}
	dir := filepath.Dir(gjConfig)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(dir, ".openneko-graphjin-supervisor.sh"))
	pool, err := pgxpool.New(ctx, admin.DSN())
	if err != nil {
		return err
	}
	defer pool.Close()
	store, err := gjstore.Open(ctx, pool, admin, configDir, dir, orgID)
	if err != nil {
		return err
	}
	// Serve is not up at this step; it loads the document when it starts.
	store.Reloaded = nil
	_, version, err := store.Read(ctx)
	if err != nil {
		return err
	}
	if version != gjhost.NoStoredConfig {
		// DeepORG deletes the config file when it serves the store. A file
		// that is here again came back with a return to an earlier release.
		if text, err := os.ReadFile(gjConfig); err == nil {
			imported, err := gjstore.Import(text, dir)
			if err != nil {
				return fmt.Errorf("%s: %w", gjConfig, err)
			}
			applied, err := store.Apply(ctx, gjstore.Change{Actor: "migration", Reason: "import of " + filepath.Base(gjConfig) + ", which an earlier release wrote",
				Edit: func([]byte) ([]byte, error) { return imported.Document, nil }})
			if err != nil {
				return fmt.Errorf("%s: %w", gjConfig, err)
			}
			if applied.Changed {
				fmt.Fprintf(out, "%s differs from the stored DeepORG configuration, so it is the new version; the history holds the version before it (%d secrets and %d key files moved in)\n",
					gjConfig, imported.Secrets, imported.KeyFiles)
			}
		} else if !os.IsNotExist(err) {
			return err
		}
		var r gjconfig.Result
		applied, err := store.Apply(ctx, gjstore.Change{Actor: "start", Reason: "settings that this release needs", Edit: func(doc []byte) ([]byte, error) {
			var err error
			r, err = gjconfig.ReconcileDocument(string(doc))
			return []byte(r.Content), err
		}})
		if err != nil {
			return err
		}
		if applied.Changed {
			fmt.Fprintf(out, "updated the stored DeepORG configuration: system block %t, write policy %t, managed folders %t\n", r.System, r.WritePolicy, r.Paths)
		}
		return nil
	}
	from, reason := gjConfig, "import of "+filepath.Base(gjConfig)
	text, err := os.ReadFile(gjConfig)
	if os.IsNotExist(err) {
		if seed == "" {
			return fmt.Errorf("the DeepORG store holds no configuration and no --graphjin-seed is set")
		}
		from, reason = seed, "first configuration"
		text, err = os.ReadFile(seed)
	}
	if err != nil {
		return err
	}
	imported, err := gjstore.Import(text, dir)
	if err != nil {
		return fmt.Errorf("%s: %w", from, err)
	}
	if _, err := store.Apply(ctx, gjstore.Change{Actor: "migration", Reason: reason,
		Edit: func([]byte) ([]byte, error) { return imported.Document, nil }}); err != nil {
		return fmt.Errorf("%s: %w", from, err)
	}
	fmt.Fprintf(out, "customer DeepORG configuration written to the store from %s (%d secrets and %d key files moved in)\n", from, imported.Secrets, imported.KeyFiles)
	return nil
}
