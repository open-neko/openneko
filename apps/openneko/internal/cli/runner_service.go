package cli

import (
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/open-neko/neko/apps/openneko/internal/confine"
	"github.com/open-neko/neko/apps/openneko/internal/llm"
	"github.com/open-neko/neko/apps/openneko/internal/native"
	"github.com/open-neko/neko/apps/openneko/internal/runnerlink"
	"github.com/open-neko/neko/apps/openneko/internal/webfront"
	"github.com/open-neko/openneko/apps/ax-harness/keydoor"
	"github.com/open-neko/openneko/apps/ax-harness/serve"
)

func newRunnerCmd() *cobra.Command {
	var addr, sandboxURL string
	var maxTurns int
	cmd := &cobra.Command{
		Use:   "runner",
		Short: "Run the agent turns of core in another container (the agent runner service)",
		Long: `Runs agent turns for openneko web over the network, for a serverless
install where the runner is a service of its own. Web sends each turn to
OPENNEKO_RUNNER_URL. Both sides prove OPENNEKO_RUNNER_SECRET, and the secret
never goes over the network.

Each turn brings the files of its folders. The runner service runs the turn
in a folder of its own and sends the changed files back before the turn ends.
Its model calls go back over the same connection to the key door of the web
that started the turn. The runner service holds no model key, no database
login and no secret key.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := native.NotifyStop(cmd.Context())
			defer stop()
			out, errOut := cmd.OutOrStdout(), cmd.ErrOrStderr()
			secret := runnerlink.Secret()
			if secret == "" {
				return errors.New("openneko runner needs OPENNEKO_RUNNER_SECRET, the secret that web holds as well")
			}
			if names := dropRunnerSecrets(os.Environ()); len(names) > 0 {
				fmt.Fprintf(errOut, "warning: openneko runner removes %s from its environment; the runner holds no model key, database login or secret key\n", strings.Join(names, ", "))
			}
			if _, err := guardAgentSocket(); err != nil {
				return err
			}
			tmp, err := serveTemp(os.TempDir())
			if err != nil {
				return err
			}
			defer os.RemoveAll(tmp.Base)
			if err := os.Setenv("TMPDIR", tmp.Turns); err != nil {
				return err
			}
			doorPath := strings.TrimSpace(os.Getenv(keydoor.SocketEnv))
			if doorPath == "" {
				doorPath = filepath.Join(tmp.Sockets, keydoor.SocketName)
				if err := os.Setenv(keydoor.SocketEnv, doorPath); err != nil {
					return err
				}
			}
			router := &runnerlink.DoorRouter{}
			doorDone, err := llm.ListenDoorHandler(ctx, doorPath, router)
			if err != nil {
				return err
			}
			turnsRoot := filepath.Join(webfront.AgentRunsDir(), "remote-turns")
			if err := os.MkdirAll(turnsRoot, 0o700); err != nil {
				return err
			}
			ln, err := net.Listen("tcp", addr)
			if err != nil {
				return err
			}
			hostState, start, err := confineTurnHost(errOut, serveFolders{agentRuns: webfront.AgentRunsDir(), sandboxURL: sandboxURL})
			if err != nil {
				_ = ln.Close()
				return err
			}
			srv, err := agentServer(out, "", maxTurns, start, hostState, confine.State{})
			if err != nil {
				_ = ln.Close()
				return err
			}
			hs := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: &runnerlink.Service{Guard: runnerlink.NewGuard(secret), Turns: srv,
				Root: turnsRoot, Door: router, Log: log.New(errOut, "", 0)}}
			fmt.Fprintf(out, "openneko runner listening on %s\n", ln.Addr())
			errc := make(chan error, 1)
			go func() { errc <- hs.Serve(ln) }()
			var result error
			select {
			case err := <-errc:
				if !errors.Is(err, http.ErrServerClosed) {
					result = err
				}
			case err := <-doorDone:
				result = fmt.Errorf("the key door socket stopped: %w", err)
			case <-ctx.Done():
			}
			_ = hs.Close()
			return result
		},
	}
	cmd.Flags().StringVar(&addr, "addr", envOr(runnerlink.AddrEnv, ":"+envOr("PORT", "8095")), "Listen address; without OPENNEKO_RUNNER_ADDR, PORT sets the port on all interfaces")
	cmd.Flags().StringVar(&sandboxURL, "sandbox-url", os.Getenv("OPENNEKO_SANDBOX_URL"), "Sandbox service for agent terminal commands; empty turns the terminal off. Its key is read from OPENNEKO_SANDBOX_KEY")
	cmd.Flags().IntVar(&maxTurns, "max-turns", envInt("OPENNEKO_SERVE_MAX_TURNS", 32), "Agent turns that run at once; more are refused")
	return cmd
}

// runnerSecretNames are the secrets of web and serve that the runner never
// needs, beside the model keys and database addresses that serve drops.
var runnerSecretNames = []string{"OPENNEKO_SECRET_KEY", "NEKO_SECRET_KEY", "NEKO_PG_PASSWORD", "OPENNEKO_DATA_SECRET", "OPENNEKO_JOBS_WAKE_TOKEN",
	"OPENNEKO_STATE_BUCKET_KEY_ID", "OPENNEKO_STATE_BUCKET_SECRET", "OPENNEKO_FILES_BUCKET_KEY_ID", "OPENNEKO_FILES_BUCKET_SECRET"}

// dropRunnerSecrets removes from the environment each secret that the runner
// must not hold, and names them.
func dropRunnerSecrets(environ []string) []string {
	names := serve.KeyEnvNames(environ)
	for _, entry := range environ {
		name, value, _ := strings.Cut(entry, "=")
		if value != "" && slices.Contains(runnerSecretNames, name) {
			names = append(names, name)
		}
	}
	for _, name := range names {
		_ = os.Unsetenv(name)
	}
	return names
}
