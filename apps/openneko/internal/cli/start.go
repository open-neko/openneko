package cli

import (
	"context"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/open-neko/neko/apps/openneko/assets"
	"github.com/open-neko/neko/apps/openneko/internal/compose"
	"github.com/open-neko/neko/apps/openneko/internal/config"
	"github.com/open-neko/neko/apps/openneko/internal/db"
	"github.com/open-neko/neko/apps/openneko/internal/setup"
)

func newStartCmd() *cobra.Command {
	var mode string
	var detach bool
	var skipMigrate bool
	var pullPolicy, webDir, databaseURLFlag string
	var runNative, sandboxOn, sandboxOff bool
	var computerOn, computerOff bool
	cmd := &cobra.Command{
		Use:   "start",
		Short: "Bring up the OpenNeko stack",
		Long: `Bring up the OpenNeko stack via docker compose.

Modes:
  prod  Core services only (default; production stack)
  dev   Developer defaults; source checkouts should use pnpm dev:setup + pnpm dev
  demo  Core + AdventureWorks trial bundle

With --native, or on an installation that a native start made, start runs
openneko serve and openneko web as processes on this host under one
supervisor, with no Docker. The database is external, by URL. Logs and
state go to $XDG_DATA_HOME/openneko/logs and run.

A Docker install starts the sandbox service, which runs the agent's terminal
commands. --no-sandbox turns it off and --sandbox turns it on again. OpenNeko
saves the choice for later starts and upgrades.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if _, ok := nativeInstall(); ok || runNative {
				return startNative(cmd, webDir, databaseURLFlag, detach, skipMigrate)
			}
			if err := applySandboxFlags(sandboxOn, sandboxOff); err != nil {
				return err
			}
			if err := applyComputerFlags(computerOn, computerOff); err != nil {
				return err
			}
			ctx, cancel := context.WithCancel(cmd.Context())
			defer cancel()
			selectedMode, err := modeForStart(cmd, mode)
			if err != nil {
				return err
			}
			// Same host checks setup runs; `start` used to skip them and race
			// straight into an opaque compose failure (port conflict with a
			// neighboring stack, docker gone away). A stack already answering
			// legitimately holds the ports, so only a fresh bring-up checks.
			if !setup.NewClient(webBaseURL()).Ready(ctx) {
				if err := runPreflight(cmd.OutOrStdout()); err != nil {
					return err
				}
			}
			return bringUpStack(ctx, cmd, selectedMode, bringUpOptions{
				detach:      detach,
				skipMigrate: skipMigrate,
				pullPolicy:  pullPolicy,
			})
		},
	}
	cmd.Flags().StringVar(&mode, "mode", "prod", "Stack mode: prod|dev|demo")
	cmd.Flags().BoolVarP(&detach, "detach", "d", false, "Run in the background after services start")
	cmd.Flags().BoolVar(&skipMigrate, "skip-migrate", false, "Skip running migrations on start (advanced)")
	cmd.Flags().BoolVar(&runNative, "native", false, "Run the processes on this host, with no Docker")
	cmd.Flags().StringVar(&databaseURLFlag, "database-url", "", "Native: OpenNeko's Postgres URL, stored encrypted in config.json")
	cmd.Flags().StringVar(&webDir, "web-dir", "", "Native: folder of the built web app (default: share/openneko/web beside the release's bin folder)")
	cmd.Flags().BoolVar(&sandboxOff, "no-sandbox", false, "Docker: run no built-in sandbox; OpenNeko saves the choice")
	cmd.Flags().BoolVar(&sandboxOn, "sandbox", false, "Docker: run the built-in sandbox again after --no-sandbox")
	cmd.Flags().BoolVar(&computerOff, "no-computer", false, "Docker: run no computer service for the bots; OpenNeko saves the choice")
	cmd.Flags().BoolVar(&computerOn, "computer", false, "Docker: run the computer service again after --no-computer")
	cmd.Flags().StringVar(&pullPolicy, "pull", "", "Override compose pull policy: always|missing|never (default: compose decides)")
	return cmd
}

// bringUpOptions controls a stack bring-up. `start` and `setup` share the same
// staged flow; setup sets quiet to trim the install chatter into clean step
// lines (it adds --quiet-pull and skips the verbose pre-pull banner).
type bringUpOptions struct {
	detach      bool
	skipMigrate bool
	pullPolicy  string
	quiet       bool
}

// bringUpStack runs the start steps in order, then `compose up`. `start` and
// `setup` share it.
func bringUpStack(ctx context.Context, cmd *cobra.Command, mode compose.Mode, opts bringUpOptions) error {
	m := mode
	if m == "" {
		m = compose.ModeProd
	}
	sup := compose.New(assets.ComposeFS)
	project, err := sup.ProjectName(m)
	if err != nil {
		return err
	}
	files, err := stackFiles(ctx, sup, m, project)
	if err != nil {
		return err
	}
	noteSandboxSkip(cmd.ErrOrStderr(), sup)
	if err := warnStackSocketMounts(cmd.ErrOrStderr(), files); err != nil {
		return err
	}
	if err := warnSandboxRoutesOut(cmd.ErrOrStderr(), files); err != nil {
		return err
	}
	previousSkipMigrate, hadSkipMigrate := os.LookupEnv("OPENNEKO_SKIP_MIGRATE")
	if opts.skipMigrate {
		_ = os.Setenv("OPENNEKO_SKIP_MIGRATE", "1")
	} else {
		_ = os.Unsetenv("OPENNEKO_SKIP_MIGRATE")
	}
	defer func() {
		if hadSkipMigrate {
			_ = os.Setenv("OPENNEKO_SKIP_MIGRATE", previousSkipMigrate)
		} else {
			_ = os.Unsetenv("OPENNEKO_SKIP_MIGRATE")
		}
	}()

	pullFlag := []string{}
	if opts.pullPolicy != "" {
		switch opts.pullPolicy {
		case "always", "missing", "never":
			pullFlag = []string{"--pull", opts.pullPolicy}
		default:
			return fmt.Errorf("--pull must be one of: always, missing, never (got %q)", opts.pullPolicy)
		}
	}
	quietPull := []string{}
	if opts.quiet {
		quietPull = []string{"--quiet-pull"}
	}

	runFlags := append(append([]string{}, pullFlag...), quietPull...)
	if err := runStartSteps(ctx, sup, project, files, m, runFlags); err != nil {
		return err
	}
	restoreBind, err := publishWebForSignIn(ctx, cmd.OutOrStdout(), sup, project, files, runFlags)
	if err != nil {
		return err
	}
	defer restoreBind()

	// --remove-orphans retires services a newer release dropped.
	upArgs := []string{"up", "--remove-orphans"}
	if opts.detach {
		upArgs = append(upArgs, "-d")
	}
	upArgs = append(upArgs, pullFlag...)
	upArgs = append(upArgs, quietPull...)
	code, err := sup.Run(ctx, project, files, upArgs, os.Stdout, os.Stderr)
	if err != nil {
		return err
	}
	if code != 0 {
		return WithExit(code, nil)
	}
	return nil
}

// defaultConn resolves the metadata-DB connection. Precedence: the local
// config.json (written by /setup after the operator rotates the bootstrap
// password) wins over env vars, which win over hardcoded defaults. This
// matches the TS reader in packages/db/src/local-config.ts so every consumer
// — Go migrate, web, serve, graphjin — converges on the rotated password.
func defaultConn() (db.ConnConfig, error) {
	conn := db.ConnConfig{
		Host:     envOr("NEKO_PG_HOST", "127.0.0.1"),
		Port:     envInt("NEKO_PG_PORT", envInt("OPENNEKO_DB_PORT", 5432)),
		User:     envOr("NEKO_PG_USER", "neko"),
		Password: envOr("NEKO_PG_PASSWORD", "secret"),
		Database: envOr("NEKO_PG_DATABASE", "neko"),
		SSLMode:  envOr("NEKO_PG_SSLMODE", "disable"),
	}
	local, _ := config.ReadLocal("")
	if local.Pg != nil {
		if local.Pg.Host != "" {
			conn.Host = local.Pg.Host
		}
		if local.Pg.Port != 0 {
			conn.Port = local.Pg.Port
		}
		if local.Pg.User != "" {
			conn.User = local.Pg.User
		}
		if local.Pg.Password != "" {
			conn.Password = local.Pg.Password
		}
		if local.Pg.Database != "" {
			conn.Database = local.Pg.Database
		}
		if local.Pg.SSLMode != "" {
			conn.SSLMode = local.Pg.SSLMode
		}
	}
	// OPENNEKO_PG_ENV_OVERRIDE=1 puts set env vars ahead of config.json, as
	// packages/db does for host processes in development.
	if os.Getenv("OPENNEKO_PG_ENV_OVERRIDE") == "1" {
		conn.Host = envOr("NEKO_PG_HOST", conn.Host)
		conn.Port = envInt("NEKO_PG_PORT", conn.Port)
		conn.User = envOr("NEKO_PG_USER", conn.User)
		conn.Password = envOr("NEKO_PG_PASSWORD", conn.Password)
		conn.Database = envOr("NEKO_PG_DATABASE", conn.Database)
		conn.SSLMode = envOr("NEKO_PG_SSLMODE", conn.SSLMode)
	}
	url, err := databaseURL(local)
	if err != nil {
		return db.ConnConfig{}, err
	}
	conn.URL = url
	return conn, nil
}

func databaseURL(local config.Local) (string, error) {
	if composeURL.container != "" && os.Getenv(config.DatabaseURLEnv) == composeURL.container {
		if composeURL.operator != "" {
			return composeURL.operator, nil
		}
		return config.StoredDatabaseURL("", local)
	}
	return config.DatabaseURL("", local)
}

func envOr(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		var x int
		_, err := fmt.Sscanf(v, "%d", &x)
		if err == nil {
			return x
		}
	}
	return fallback
}
