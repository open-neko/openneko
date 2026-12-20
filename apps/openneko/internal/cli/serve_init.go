package cli

import (
	"context"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/spf13/cobra"

	"github.com/open-neko/neko/apps/openneko/internal/config"
	"github.com/open-neko/neko/apps/openneko/internal/db"
	"github.com/open-neko/neko/apps/openneko/internal/files"
	"github.com/open-neko/neko/apps/openneko/internal/gjconfig"
	"github.com/open-neko/neko/apps/openneko/internal/gjstore"
	"github.com/open-neko/neko/apps/openneko/internal/native"
	"github.com/open-neko/neko/apps/openneko/internal/secretenv"
	"github.com/open-neko/neko/apps/openneko/internal/statestore"
)

const (
	filesRoleLabel      = "openneko-files-role:v1"
	serveTokenKeyFile   = "token.key"
	serveDatabaseFile   = "database.url"
	retiredSubsFile     = "subscriptions.url"
	serveStoreFile      = "graphjin-store.url"
	serveStoreKeyFile   = "graphjin-store.key"
	serveGraphJinJWT    = "graphjin-jwt.secret"
	serveCredentialsEnv = "OPENNEKO_SERVE_CREDENTIALS"
)

// serveHandNames maps each serve credential file to the name that serve
// reads when the start step hands the value over in memory.
var serveHandNames = map[string]string{
	serveTokenKeyFile: native.ServeTokenKeyEnv,
	serveDatabaseFile: native.ServeDatabaseURLEnv,
	serveStoreFile:    native.StoreDatabaseURLEnv,
	serveStoreKeyFile: native.StoreKeyEnv,
	serveGraphJinJWT:  native.GraphJinJWTEnv,
}

func newServeInitCmd() *cobra.Command {
	var dir, gjConfig, gjSeed string
	var hand, hold, check bool
	cmd := &cobra.Command{
		Use:    "serve-init",
		Short:  "Write the narrow credentials that openneko serve reads",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if check {
				return checkServeCredentials(dir)
			}
			if hold && dir == "" {
				return fmt.Errorf("--hold needs --dir")
			}
			if err := config.RetireSecretKeyFile(""); err != nil {
				return err
			}
			admin, err := defaultConn()
			if err != nil {
				return err
			}
			notes := cmd.OutOrStdout()
			if hand {
				notes = cmd.ErrOrStderr()
				values, err := serveCredentials(cmd.Context(), admin, "")
				if err != nil {
					return err
				}
				handed := map[string]string{}
				for file, value := range values {
					handed[serveHandNames[file]] = value
				}
				if _, err := cmd.OutOrStdout().Write(secretenv.Line(handed)); err != nil {
					return err
				}
			} else if dir != "" {
				if err := writeServeCredentials(cmd.Context(), admin, "", dir); err != nil {
					return err
				}
				fmt.Fprintf(notes, "openneko serve credentials written to %s\n", dir)
			} else if _, err := serveCredentials(cmd.Context(), admin, ""); err != nil {
				return err
			}
			if old := os.Getenv("OPENNEKO_OLD_SERVE_CREDENTIALS"); old != "" {
				for _, file := range []string{serveTokenKeyFile, serveDatabaseFile, serveStoreFile, serveStoreKeyFile, serveGraphJinJWT, retiredSubsFile} {
					if err := os.Remove(filepath.Join(old, file)); err != nil && !os.IsNotExist(err) {
						return fmt.Errorf("delete the old serve login %s: %w", file, err)
					}
				}
			}
			if hold {
				ctx, stop := native.NotifyStop(cmd.Context())
				defer stop()
				<-ctx.Done()
				return nil
			}
			return prepareGraphjinStore(cmd.Context(), notes, admin, "", gjConfig, gjSeed)
		},
	}
	cmd.Flags().StringVar(&dir, "dir", os.Getenv(serveCredentialsEnv), "Folder for the serve credentials; empty with no --hand sets up the serve roles and writes nothing")
	cmd.Flags().BoolVar(&hold, "hold", false, "Stay up after the credentials are in --dir, so that a memory volume keeps them")
	cmd.Flags().BoolVar(&check, "check", false, "Only check that --dir holds each credential")
	cmd.Flags().BoolVar(&hand, "hand", false, "Print the credentials as one JSON line and write no file; the start step hands the line to serve")
	cmd.Flags().StringVar(&gjConfig, "graphjin-config", os.Getenv("OPENNEKO_GRAPHJIN_CONFIG"), "Path in the folder of the customer DeepORG; a config file there from an earlier release moves into the store. Empty skips the DeepORG step")
	cmd.Flags().StringVar(&gjSeed, "graphjin-seed", os.Getenv("OPENNEKO_GRAPHJIN_SEED"), "Template for the customer DeepORG configuration of a new install")
	return cmd
}

func writeServeCredentials(ctx context.Context, admin db.ConnConfig, configDir, dir string) error {
	values, err := serveCredentials(ctx, admin, configDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(dir, retiredSubsFile)); err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, file := range []string{serveDatabaseFile, serveStoreFile, serveStoreKeyFile, serveGraphJinJWT, serveTokenKeyFile} {
		if err := writeFileAtomic(filepath.Join(dir, file), []byte(values[file]+"\n")); err != nil {
			return err
		}
	}
	return nil
}

// serveCredentials sets up the serve roles and returns each credential of
// serve under its file name.
func serveCredentials(ctx context.Context, admin db.ConnConfig, configDir string) (map[string]string, error) {
	if err := config.EnsureSecretKey(configDir); err != nil {
		return nil, fmt.Errorf("read the secret-key: %w", err)
	}
	tokenKey, err := config.SigningSecret(configDir, files.TokenLabel)
	if err != nil {
		return nil, err
	}
	conn, err := pgx.Connect(ctx, admin.DSN())
	if err != nil {
		return nil, err
	}
	defer conn.Close(ctx)
	var database string
	if err := conn.QueryRow(ctx, "select current_database()").Scan(&database); err != nil {
		return nil, err
	}
	values := map[string]string{serveTokenKeyFile: hex.EncodeToString(tokenKey)}
	for _, r := range []struct {
		role, label, file string
		grants            []string
	}{
		{db.FilesRole(database), filesRoleLabel, serveDatabaseFile, filesGrants(os.Getenv)},
		{db.GraphjinStoreRole(database), gjstore.RoleLabel, serveStoreFile, nil},
	} {
		pw, err := config.SigningSecret(configDir, r.label)
		if err != nil {
			return nil, err
		}
		password := hex.EncodeToString(pw)
		if err := ensureServeRole(ctx, conn, r.role, password, r.grants); err != nil {
			return nil, err
		}
		if values[r.file], err = gjstore.RoleURL(admin, r.role, password); err != nil {
			return nil, err
		}
	}
	if err := retireSubscriptionsRole(ctx, conn, db.RetiredSubscriptionsRole(database)); err != nil {
		return nil, err
	}
	if err := ensureStoreSchema(ctx, conn, database, db.GraphjinStoreRole(database)); err != nil {
		return nil, err
	}
	sealKey, err := config.SigningSecret(configDir, gjstore.SealLabel)
	if err != nil {
		return nil, err
	}
	values[serveStoreKeyFile] = hex.EncodeToString(sealKey)
	orgID, _, err := bootstrapOrg(ctx, admin)
	if err != nil {
		return nil, fmt.Errorf("find or create the organization: %w", err)
	}
	if values[serveGraphJinJWT], err = gjconfig.SigningSecretB64(configDir, orgID); err != nil {
		return nil, err
	}
	return values, nil
}

var (
	filesRoleGrants = []string{
		"grant usage on schema public to %s",
		"grant select, insert, update, delete on file_content_file, file_content_unit, file_content_table to %s",
		"grant usage, select on sequence file_content_unit_id_seq to %s",
	}
)

// stateFileGrants let the data role keep the DeepORG folder in step with
// the bucket when the install uses the shared state store.
var stateFileGrants = []string{
	"grant select, insert, update on state_file to %s",
	"grant usage, select on sequence state_file_seq to %s",
}

func filesGrants(getenv func(string) string) []string {
	if c, err := statestore.FromEnv(getenv); err == nil && c.Shared {
		return append(append([]string{}, filesRoleGrants...), stateFileGrants...)
	}
	return filesRoleGrants
}

// ensureStoreSchema makes the schema of DeepORG's store and lets role work
// in it. DeepORG finds the schema at its start, so role needs no right on
// the database. An install from an early 7.0 build gave role CREATE on the
// database; this takes it back.
func ensureStoreSchema(ctx context.Context, conn *pgx.Conn, database, role string) error {
	schema, quoted := pgx.Identifier{db.GraphjinStoreSchema}.Sanitize(), pgx.Identifier{role}.Sanitize()
	if _, err := conn.Exec(ctx, "create schema if not exists "+schema); err != nil {
		return fmt.Errorf("create the schema %s (`openneko database check` prints the SQL): %w", db.GraphjinStoreSchema, err)
	}
	var works, onDatabase bool
	const rights = "select has_schema_privilege($1, $2, 'USAGE') and has_schema_privilege($1, $2, 'CREATE'), has_database_privilege($1, current_database(), 'CREATE')"
	if err := conn.QueryRow(ctx, rights, role, db.GraphjinStoreSchema).Scan(&works, &onDatabase); err != nil {
		return err
	}
	if !works {
		if _, err := conn.Exec(ctx, "grant usage, create on schema "+schema+" to "+quoted); err != nil {
			return fmt.Errorf("let the %s role work in the schema %s: %w", role, db.GraphjinStoreSchema, err)
		}
	}
	if onDatabase {
		if _, err := conn.Exec(ctx, "revoke create on database "+pgx.Identifier{database}.Sanitize()+" from "+quoted); err != nil {
			return fmt.Errorf("take CREATE on %s back from the %s role: %w", database, role, err)
		}
	}
	return nil
}

// retireSubscriptionsRole takes the rights and the login from the role of the
// removed subscriptions DeepORG, then drops it. A login that cannot drop the
// role leaves it with no rights and no login.
func retireSubscriptionsRole(ctx context.Context, conn *pgx.Conn, role string) error {
	var exists bool
	if err := conn.QueryRow(ctx, "select exists (select from pg_roles where rolname = $1)", role).Scan(&exists); err != nil || !exists {
		return err
	}
	quoted := pgx.Identifier{role}.Sanitize()
	for _, q := range []string{
		"revoke all on workflow_output from " + quoted,
		"revoke all on schema public from " + quoted,
		"alter role " + quoted + " with nologin password null",
	} {
		if _, err := conn.Exec(ctx, q); err != nil {
			return fmt.Errorf("retire the %s role: %w", role, err)
		}
	}
	_, _ = conn.Exec(ctx, "drop role "+quoted)
	return nil
}

func ensureServeRole(ctx context.Context, conn *pgx.Conn, role, password string, grants []string) error {
	quoted := pgx.Identifier{role}.Sanitize()
	var exists bool
	if err := conn.QueryRow(ctx, "select exists (select from pg_roles where rolname = $1)", role).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		if _, err := conn.Exec(ctx, "create role "+quoted+" nologin"); err != nil {
			return fmt.Errorf("create the %s role (the database login needs CREATEROLE; `openneko database check` prints the SQL): %w", role, err)
		}
	}
	for _, grant := range grants {
		if _, err := conn.Exec(ctx, fmt.Sprintf(grant, quoted)); err != nil {
			return fmt.Errorf("grant the %s role its rights: %w", role, err)
		}
	}
	if _, err := conn.Exec(ctx, fmt.Sprintf("alter role %s with login password '%s'", quoted, password)); err != nil {
		return fmt.Errorf("set the %s password (the database login needs CREATEROLE or ADMIN on the role): %w", role, err)
	}
	return nil
}

func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o640); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// readServeCredential reads one credential of serve from dir, or from the
// values handed on stdin when dir is empty.
func readServeCredential(dir, file string) (string, error) {
	if dir == "" {
		return strings.TrimSpace(secretenv.Get(serveHandNames[file])), nil
	}
	raw, err := os.ReadFile(filepath.Join(dir, file))
	return strings.TrimSpace(string(raw)), err
}

func readServeCredentials(dir string) (tokenKey []byte, dsn string, err error) {
	from := dir
	if from == "" {
		from = "the handed credentials"
	}
	rawKey, err := readServeCredential(dir, serveTokenKeyFile)
	if err != nil {
		return nil, "", err
	}
	if tokenKey, err = hex.DecodeString(rawKey); err != nil || len(tokenKey) == 0 {
		return nil, "", fmt.Errorf("%s holds no token key", from)
	}
	if dsn, err = readServeCredential(dir, serveDatabaseFile); err != nil {
		return nil, "", err
	}
	if dsn == "" {
		return nil, "", fmt.Errorf("%s holds no database URL", from)
	}
	return tokenKey, dsn, nil
}

func checkServeCredentials(dir string) error {
	for file := range serveHandNames {
		raw, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			return err
		}
		if strings.TrimSpace(string(raw)) == "" {
			return fmt.Errorf("%s is empty", filepath.Join(dir, file))
		}
	}
	return nil
}

const serveCredentialsWait = 60 * time.Second

// waitServeCredentials waits until the serve-init container has written
// each credential to dir, at most limit.
func waitServeCredentials(ctx context.Context, dir string, limit time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		err := checkServeCredentials(dir)
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("the serve credentials are not in %s after %s: %w", dir, limit, err)
		case <-tick.C:
		}
	}
}

func serveCredentialsHanded() bool {
	return secretenv.Get(serveHandNames[serveTokenKeyFile]) != ""
}
