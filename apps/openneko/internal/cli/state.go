package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/spf13/cobra"

	"github.com/open-neko/neko/apps/openneko/internal/config"
	"github.com/open-neko/neko/apps/openneko/internal/db"
	"github.com/open-neko/neko/apps/openneko/internal/statestore"
	"github.com/open-neko/neko/apps/openneko/internal/webfront"
)

const (
	stateCleanEvery = time.Hour
	stateCleanGrace = 24 * time.Hour
	stateCleanLimit = 1000
	leaseCheck      = 10 * time.Second
	stateSyncEvery  = 5 * time.Second
	stateLastPush   = 1500 * time.Millisecond
)

// stateFolders are the local folders that the shared stores keep: the agent
// folder of each organization, and the DeepORG folder without the signal
// files between web and serve.
func stateFolders(agents, deeporg string) []statestore.Folder {
	folders := []statestore.Folder{{Name: "agents", Root: agents}}
	if deeporg != "" {
		folders = append(folders, statestore.DeepORGFolder(deeporg))
	}
	return folders
}

// sharedState is the state store of a web that runs in shared mode.
type sharedState struct {
	store *statestore.Shared
	kick  chan struct{}
	done  chan struct{}

	cleanMu   sync.Mutex
	lastClean time.Time
}

// startSharedState does nothing on a laptop. In shared mode it makes the
// database the home of the secrets, gets the shared folders, and keeps them
// in step until ctx ends.
func startSharedState(ctx context.Context, pool *pgxpool.Pool, guard *statestore.LocalGuard, out io.Writer) (*sharedState, error) {
	c, err := statestore.FromEnv(os.Getenv)
	if err != nil {
		return nil, err
	}
	if !c.Shared {
		return nil, startLocalGuard(ctx, guard, out)
	}
	store, err := statestore.Open(ctx, c, pool, stateFolders(webfront.OrgFoldersRoot(), webfront.GraphjinFolder()))
	if err != nil {
		return nil, err
	}
	if err := store.Secrets.Check(); err != nil {
		return nil, err
	}
	if err := statestore.MarkShared(ctx, pool); err != nil {
		return nil, err
	}
	store.UseSecrets()
	got, err := store.Folders.Pull(ctx)
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(out, "openneko web: the saved settings are in the database; got %d shared file(s), %s, from the bucket\n", got.Files, sizeText(got.Bytes))
	if got.Skipped > 0 {
		fmt.Fprintf(out, "openneko web: %d shared file(s) could not be written here and were passed over; openneko doctor lists them\n", got.Skipped)
	}
	s := &sharedState{store: store, kick: make(chan struct{}, 1), done: make(chan struct{})}
	go func() {
		defer close(s.done)
		store.Folders.Run(ctx, stateSyncEvery, s.kick, func(format string, args ...any) { fmt.Fprintf(out, format+"\n", args...) })
	}()
	return s, nil
}

// startLocalGuard refuses a local start on a database that marks the
// install as shared. When the database does not answer yet, web starts with
// the local settings, and the guard asks again until the database answers.
func startLocalGuard(ctx context.Context, guard *statestore.LocalGuard, out io.Writer) error {
	err := checkGuard(ctx, guard)
	if err == nil || errors.Is(err, statestore.ErrMarkedShared) {
		return err
	}
	fmt.Fprintf(out, "openneko web: the state store mode check did not run: %v; web uses the local settings and asks the database again until it answers\n", err)
	go func() {
		t := time.NewTicker(stateSyncEvery)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			if err := checkGuard(ctx, guard); err == nil || errors.Is(err, statestore.ErrMarkedShared) {
				return
			}
		}
	}()
	return nil
}

func checkGuard(ctx context.Context, guard *statestore.LocalGuard) error {
	ctx, cancel := context.WithTimeout(ctx, schemaCheckTimeout)
	defer cancel()
	return guard.Check(ctx)
}

// wrap sends the shared folders soon after each request that can change
// them.
func (s *sharedState) wrap(next http.Handler) http.Handler {
	if s == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r)
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			select {
			case s.kick <- struct{}{}:
			default:
			}
		}
	})
}

// Pull gets the changes of the other copies of web.
func (s *sharedState) Pull(ctx context.Context) error {
	_, err := s.store.Folders.Pull(ctx)
	return err
}

// Kick sends the local changes soon.
func (s *sharedState) Kick() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// Clean removes old bucket content that no file names, at most once an
// hour on each copy.
func (s *sharedState) Clean(ctx context.Context) (int, error) {
	s.cleanMu.Lock()
	if time.Since(s.lastClean) < stateCleanEvery {
		s.cleanMu.Unlock()
		return 0, nil
	}
	s.lastClean = time.Now()
	s.cleanMu.Unlock()
	return s.store.Folders.Clean(ctx, stateCleanGrace, stateCleanLimit)
}

// leadLoops runs the loops on one copy of web at a time. The copy that holds
// the lease runs them; when it stops, another copy takes the lease.
func (s *sharedState) leadLoops(ctx context.Context, pool *pgxpool.Pool, loops []webLoop, out io.Writer) {
	go statestore.HoldLease(ctx, pool, "web-live-loops", leaseCheck, func(run context.Context) {
		fmt.Fprintln(out, "openneko web: this copy runs the chat app connections, the data change triggers and the timed loops")
		for _, loop := range loops {
			loop.start(run)
		}
	})
}

// stop sends the last local changes after the loop ends.
func (s *sharedState) stop(errOut io.Writer) {
	if s == nil {
		return
	}
	<-s.done
	ctx, cancel := context.WithTimeout(context.Background(), stateLastPush)
	defer cancel()
	if _, err := s.store.Folders.Push(ctx); err != nil {
		fmt.Fprintf(errOut, "openneko web: the last changes of the shared folders were not sent: %v\n", err)
	}
}

func sizeText(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}

func newMigrateStateCmd() *cobra.Command {
	var replace, emptySettings, signInOff bool
	var agents, deeporg string
	cmd := &cobra.Command{
		Use:   "state",
		Short: "Copy the saved settings and folders of this install into the shared stores",
		Long: `Copies secrets.json into the database and the agent and DeepORG folders
into the bucket of OPENNEKO_STATE_BUCKET, for an install that moves to a
serverless platform. Set OPENNEKO_STATE_STORE=shared, the bucket settings and
the database of the new install. The new install must use the same secret
key as this install.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			out := cmd.OutOrStdout()
			c, err := statestore.FromEnv(os.Getenv)
			if err != nil {
				return err
			}
			if !c.Shared {
				return fmt.Errorf("set %s=shared and %s: the copy writes into the shared stores", statestore.ModeEnv, statestore.BucketEnv)
			}
			target, err := defaultConn()
			if err != nil {
				return err
			}
			pool, err := db.Open(ctx, target, "openneko migrate state", nil)
			if err != nil {
				return err
			}
			defer pool.Close()
			store, err := statestore.Open(ctx, c, pool, stateFolders(agents, deeporg))
			if err != nil {
				return err
			}
			works, err := webfront.SignInWorks(ctx, pool)
			if err != nil {
				return err
			}
			copied, err := store.CopyLocal(ctx, "", statestore.CopyOptions{Replace: replace, EmptySettings: emptySettings, SignInOff: signInOff,
				SignInWorks: works, Report: func(line string) { fmt.Fprintln(out, line) }})
			if err != nil {
				return err
			}
			if err := statestore.MarkShared(ctx, pool); err != nil {
				return err
			}
			fmt.Fprintf(out, "Copied %d saved setting(s) in %d section(s) into the database.\n", copied.Values, copied.Sections)
			for _, f := range store.Folders.List {
				m := copied.Folders[f.Name]
				fmt.Fprintf(out, "Copied %d file(s), %s, of the %s folder %s into the bucket.\n", m.Files, sizeText(m.Bytes), f.Name, f.Root)
			}
			where := "the OPENNEKO_SECRET_KEY of this install"
			if _, err := os.Stat(config.File("", "secret-key")); err == nil {
				where = "the file " + config.File("", "secret-key")
			}
			fmt.Fprintf(out, "Give the new install the secret key of this install as OPENNEKO_SECRET_KEY: use %s. Without it, the new install cannot read the copied settings.\n", where)
			return nil
		},
	}
	cmd.AddCommand(newAcceptEmptySettingsCmd())
	cmd.Flags().BoolVar(&replace, "replace", false, "Put the saved settings and files of this install in place of those that the shared stores hold")
	cmd.Flags().BoolVar(&emptySettings, "replace-empty-settings", false, "With --replace, clear the saved settings of the shared stores when this install has none")
	cmd.Flags().BoolVar(&signInOff, "allow-sign-in-off", false, "With --replace, turn sign-in off when the shared install has it on and this install has none")
	cmd.Flags().StringVar(&agents, "agents-folder", webfront.OrgFoldersRoot(), "The agent folder of this install")
	cmd.Flags().StringVar(&deeporg, "deeporg-folder", webfront.GraphjinFolder(), "The DeepORG folder of this install; empty copies none")
	return cmd
}

func newAcceptEmptySettingsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "accept-empty",
		Short: "Record that the empty saved settings of the shared stores are empty on purpose",
		Long: `When the saved settings in the database are empty but this install had
settings before, web refuses every request that needs sign-in, because it
cannot tell a loss from a choice. This command records that the settings
are empty on purpose. Sign-in is then off. A web that other computers can
reach then asks for the setup key until someone turns sign-in on. Run it
with OPENNEKO_STATE_STORE=shared, the database of the install and its
secret key. It changes nothing when the saved settings hold values.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			out := cmd.OutOrStdout()
			c, err := statestore.FromEnv(os.Getenv)
			if err != nil {
				return err
			}
			if !c.Shared {
				return fmt.Errorf("set %s=shared: this command changes the saved settings in the database", statestore.ModeEnv)
			}
			target, err := defaultConn()
			if err != nil {
				return err
			}
			pool, err := db.Open(ctx, target, "openneko migrate state accept-empty", nil)
			if err != nil {
				return err
			}
			defer pool.Close()
			fmt.Fprintln(out, "This records that the saved settings in the database are empty on purpose. Sign-in goes off. Until someone turns sign-in on, a web that other computers can reach asks for the setup key.")
			if err := (&statestore.PGSecrets{Pool: pool}).AcceptEmpty("", time.Now()); err != nil {
				return err
			}
			fmt.Fprintln(out, "Done. Restart web, or wait a second, then open OpenNeko and turn sign-in on.")
			return nil
		},
	}
}
