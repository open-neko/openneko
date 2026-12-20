package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/spf13/cobra"

	"github.com/open-neko/neko/apps/openneko/assets"
	"github.com/open-neko/neko/apps/openneko/internal/appdir"
	"github.com/open-neko/neko/apps/openneko/internal/config"
	"github.com/open-neko/neko/apps/openneko/internal/db"
	"github.com/open-neko/neko/apps/openneko/internal/gjstore"
	"github.com/open-neko/neko/apps/openneko/internal/jobs"
	"github.com/open-neko/neko/apps/openneko/internal/llm"
	"github.com/open-neko/neko/apps/openneko/internal/native"
	"github.com/open-neko/neko/apps/openneko/internal/secretenv"
	"github.com/open-neko/neko/apps/openneko/internal/statestore"
	"github.com/open-neko/neko/apps/openneko/internal/version"
	"github.com/open-neko/neko/apps/openneko/internal/webfront"
)

const (
	jobsStopGrace          = 5 * time.Second
	webPublishedAddressEnv = "OPENNEKO_WEB_PUBLISHED_ADDRESS"
)

func newWebCmd() *cobra.Command {
	var addr, dir string
	var runJobs bool
	cmd := &cobra.Command{
		Use:   "web",
		Args:  cobra.NoArgs,
		Short: "Serve the web app, its request gate, and the /api/v1 HTTP API",
		Long: `Serves the static web app, applies the request gate, and answers /api/v1
and its /api aliases.

Web runs in production mode unless OPENNEKO_ENV is development. Its cookies
are Secure when OPENNEKO_PUBLIC_URL is https, or when no public URL is set in
production mode; an http public URL gives plain cookies. It reads and writes users, sessions, devices, groups, the
business profile, personal pack connections and the audit chain with the main
database login, and reads secrets.json for pack OAuth client IDs and sign-in
settings.

Web runs the background jobs on the River queue in the river schema. With
--jobs=false (OPENNEKO_WEB_JOBS=false) web runs no job; it still queues jobs
for a web that runs them.

POST /internal/jobs/wake with "Authorization: Bearer $OPENNEKO_JOBS_WAKE_TOKEN"
inserts the due cron jobs. On a web with its jobs off, the call then runs the
queues until no job is ready or max_seconds (default 50, at most 300) passes.
Without OPENNEKO_JOBS_WAKE_TOKEN, every call gets 401.

With OPENNEKO_SCHEDULER=external, web starts no timer for the timed work:
an outside scheduler calls POST /internal/tick with the same token, for
example each minute. One call inserts the due cron jobs, runs the stale-run
sweep, the pack OAuth refresh and the inbound channel retry once, and, on a
web with its jobs off, runs the queues for up to max_seconds (at most 3540).
GET /readyz answers 200 while web reaches its database and is not stopping.

With OPENNEKO_STATE_STORE=shared, web keeps the saved settings sealed in the
database in place of secrets.json, and keeps the agent folder and the DeepORG
folder in step with the bucket of OPENNEKO_STATE_BUCKET. It gets the shared
files at start, sends local changes every 5 seconds and after each request
that can change them, and sends the last changes at stop. ` + "`openneko migrate state`" + `
copies a local install into these stores.

With OPENNEKO_EVAL_TRACE_FILE set, web appends each run's semantic trace
with its step content (query text and rows, scrubbed) to that file, mode
600. Only an eval install sets it. Web refuses a path inside the agent,
stage or files folders.

When other computers can reach web by its address, or by OPENNEKO_PUBLIC_URL
or OPENNEKO_APP_URL, web lets in only a person who enters OPENNEKO_SETUP_KEY
(at least 32 characters) on the setup key page until the first administrator
signs in, and refuses to start when the key is not set. On a loopback
address, a request from this computer to a loopback host, with no proxy
header and from no page of another origin, is local. A saved public URL with a
host for other computers makes no request local. Every request that is not
local needs the key. The setup key page, the version and health checks and
the sign-in status (/api/v1/auth/status) need no key. Sign-in, webhooks,
pack events, the workflow run API, the pack door with an access key and
account connection callbacks check their own caller and need no key. With no OPENNEKO_SETUP_KEY, a loopback install makes its own key
once; ` + "`openneko setup-key`" + ` shows it. Web answers a wrong key after
one second; when 64 wrong keys wait, it refuses the next one at once. In a
container, OPENNEKO_WEB_PUBLISHED_ADDRESS names the host address that Docker
publishes web on. The demo (OPENNEKO_STACK_MODE=demo) on a loopback address
stays open to every request.

Web refuses to start on a database that lacks a migration of this release,
unless OPENNEKO_SKIP_MIGRATE is set.

With OPENNEKO_WEB_ADMIN_SOCKET set, web serves the pack routes of
` + "`openneko pack`" + ` on that Unix socket, mode 600. The socket has no other
check.

The admin password route changes the neko role's password and writes it to
config.json. With OPENNEKO_RESTART_WEB_ON_PASSWORD_CHANGE=1, web then stops
with exit code 0, so its supervisor starts it again.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, stop := native.NotifyStop(cmd.Context())
			defer stop()
			native.FollowSupervisor()
			if err := secretenv.ReadHanded(os.Stdin); err != nil {
				return err
			}
			if os.Getenv(secretenv.StdinEnv) == "1" {
				_ = os.Unsetenv(config.DatabaseURLEnv)
			}
			if local, _ := config.ReadLocal(""); local.SecretsBackendError() != nil {
				return local.SecretsBackendError()
			}
			if err := webfront.Check(dir); err != nil {
				return err
			}
			mode, err := webfront.SchedulerMode()
			if err != nil {
				return err
			}
			external := mode == "external"
			wakeToken := strings.TrimSpace(secretenv.Get("OPENNEKO_JOBS_WAKE_TOKEN"))
			tickIdentity, err := webfront.TickIdentityFromEnv()
			if err != nil {
				return err
			}
			if external && wakeToken == "" && tickIdentity == nil {
				return errors.New("OPENNEKO_SCHEDULER=external needs OPENNEKO_JOBS_WAKE_TOKEN or " + webfront.TickAudienceEnv + ": the outside scheduler proves itself on each call to " + webfront.TickPath)
			}
			if err := bundledAssetsCheck(); err != nil {
				return err
			}
			conn, err := defaultConn()
			if err != nil {
				return err
			}
			pool, err := db.Open(ctx, conn, "openneko web", defaultConn)
			if err != nil {
				return err
			}
			defer pool.Close()
			if err := checkSchema(ctx, cmd.ErrOrStderr(), pool); err != nil {
				return err
			}
			refused := make(chan error, 1)
			guard := &statestore.LocalGuard{Pool: pool, Getenv: os.Getenv, Refused: func(err error) {
				select {
				case refused <- err:
				default:
				}
			}}
			shared, err := startSharedState(ctx, pool, guard, cmd.OutOrStdout())
			if err != nil {
				return err
			}
			defer shared.stop(cmd.ErrOrStderr())
			webfront.ReportDeploymentProfile(func(format string, args ...any) { fmt.Fprintf(cmd.OutOrStdout(), format+"\n", args...) })
			tracePath := os.Getenv(webfront.EvalTraceEnv)
			trace, err := webfront.OpenEvalTrace(tracePath, webfront.EvalTraceRefused(envOr("OPENNEKO_FILES_DIR", filepath.Join(appdir.Data(), "files"))), os.Environ())
			if err != nil {
				return err
			}
			defer trace.Close()
			if trace != nil {
				fmt.Fprintf(cmd.OutOrStdout(), "openneko web: the eval trace is on; every run's queries and rows go to %s\n", tracePath)
			}
			status := (&webfront.Gate{SecretsDir: config.Dir(""), DB: pool}).Status(ctx)
			live := status.Live()
			inContainer := llm.InContainer()
			listen, note, err := webListenAddr(addr, cmd.Flags().Changed("addr"), live, inContainer)
			if err != nil {
				return err
			}
			demo := webfront.DemoStack()
			byAddress := webReachable(listen, inContainer, os.Getenv(webPublishedAddressEnv), os.Getenv("OPENNEKO_PUBLIC_URL"), os.Getenv("OPENNEKO_APP_URL"), demo)
			reachable := byAddress || shared != nil
			setupKey, err := webfront.CheckSetupKey(byAddress, shared != nil, status, strings.TrimSpace(secretenv.Get(webfront.SetupKeyEnv)))
			if err != nil {
				return err
			}
			localKey := false
			if !reachable && !demo && setupKey == "" {
				if setupKey, err = webfront.LocalSetupKey(config.Dir("")); err != nil {
					return fmt.Errorf("make the setup key of this install: %w", err)
				}
				localKey = true
			}
			if note != "" {
				fmt.Fprintln(cmd.ErrOrStderr(), note)
			}
			if access := webAccessNote(reachable, demo, live); access != "" {
				fmt.Fprintln(cmd.ErrOrStderr(), access)
			}
			ln, err := net.Listen("tcp", listen)
			if err != nil {
				return err
			}
			inserter, err := jobs.NewInserter(pool, "")
			if err != nil {
				_ = ln.Close()
				return err
			}
			secretsDir := config.Dir("")
			gate := webGate(secretsDir, pool, reachable, demo, inContainer, setupKey)
			gate.LocalKey = localKey
			if shared == nil {
				gate.ModeCheck = guard.Check
			} else {
				gate.Shared = true
			}
			api := newWebAPI(gate, pool, webfront.AppVersion(dir, version.Version), secretsDir, stop, inserter, trace, cmd.ErrOrStderr())
			if shared != nil {
				api.Shared = shared
			}
			api.OpenGraphJinStore = func(ctx context.Context) (*gjstore.Store, error) {
				return openGraphjinStore(ctx, pool, conn, secretsDir)
			}
			api.CheckAuditWebhook(cmd.ErrOrStderr())
			doorCtx, stopDoor := context.WithCancel(context.WithoutCancel(ctx))
			defer stopDoor()
			doorDone, err := api.StartKeyDoor(doorCtx, cmd.OutOrStdout())
			if err != nil {
				_ = ln.Close()
				return err
			}
			if socket := strings.TrimSpace(os.Getenv(webAdminSocketEnv)); socket != "" {
				stopAdmin, err := serveWebAdmin(socket, api.OperatorHandler())
				if err != nil {
					_ = ln.Close()
					return fmt.Errorf("admin socket: %w", err)
				}
				defer stopAdmin()
			}
			results, err := api.ConvertConfigRepos(ctx, false)
			reportConfigRepos(cmd.OutOrStdout(), results, false)
			if err != nil {
				fmt.Fprintf(cmd.ErrOrStderr(), "openneko web: config repository not moved: %v\n", err)
			}
			queue := &jobs.Queue{Pool: pool, MetricsOn: api.MetricsRefresh, MetricSweep: api.MetricSweep, MemorySweep: api.MemorySweep, CronSweep: api.CronSweep,
				DirectorySync: api.DirectorySync, ActionExecute: api.ActionExecute,
				SkillLearn: api.SkillLearn, BotNameSweep: api.BotNameSweep, Build: api.RunBuild, WorkflowRunFire: api.WorkflowRunFire,
				WorkflowAPISweep: api.WorkflowAPISweep, SSOSetupPoll: api.SSOSetupPoll, WorkRun: api.WorkRun, BotWake: api.BotWake, ChannelDeliver: api.ChannelDeliver, WebPush: api.WebPushDeliver,
				Embedding: jobs.Embedding{Model: api.EmbeddingModel, Embed: api.EmbedText}, External: external,
				Logf: func(format string, args ...any) { fmt.Fprintf(cmd.OutOrStdout(), format+"\n", args...) }}
			runner := startWebJobs(ctx, api, cmd.OutOrStdout(), cmd.ErrOrStderr(), func() *jobs.Runner {
				return startJobs(context.WithoutCancel(ctx), runJobs, queue, cmd.OutOrStdout(), cmd.ErrOrStderr())
			})
			webfront.SweepStagesEvery(ctx, 5*time.Minute)
			if _, err := api.MigrateLegacyChannelSecrets(); err != nil {
				fmt.Fprintf(cmd.ErrOrStderr(), "openneko web: channel settings not moved: %v\n", err)
			}
			if _, err := api.MigrateLegacySignInSecrets(); err != nil {
				fmt.Fprintf(cmd.ErrOrStderr(), "openneko web: sign-in settings not moved: %v\n", err)
			}
			if err := api.EnsureVAPIDKeys(); err != nil {
				fmt.Fprintf(cmd.ErrOrStderr(), "openneko web: VAPID keys not ready: %v\n", err)
			}
			if warning := api.ProviderCredentialWarning(ctx); warning != "" {
				fmt.Fprintln(cmd.ErrOrStderr(), warning)
			}
			if err := api.SeedDefaultActionPolicies(ctx); err != nil {
				fmt.Fprintf(cmd.ErrOrStderr(), "openneko web: default action policies not seeded: %v\n", err)
			}
			if strings.TrimSpace(os.Getenv("OPENNEKO_SERVE_URL")) != "" {
				go func() {
					moved, missing, err := api.MoveLibraryDocuments(context.WithoutCancel(ctx))
					if err != nil {
						fmt.Fprintf(cmd.ErrOrStderr(), "openneko web: library move stopped: %v\n", err)
					}
					if moved > 0 || missing > 0 {
						fmt.Fprintf(cmd.OutOrStdout(), "openneko web: moved %d library document(s) into openneko serve; %d failed\n", moved, missing)
					}
				}()
			}
			if runner != nil && shared != nil {
				shared.leadLoops(ctx, pool, webLoops(api, external), cmd.OutOrStdout())
			} else if runner != nil {
				for _, loop := range webLoops(api, external) {
					loop.start(ctx)
				}
			}
			wake := &webfront.Wake{Token: wakeToken, Queue: queue, JobsOn: runner != nil}
			if external {
				wake.Sweep, wake.MaxSeconds, wake.Stop, wake.Identity = api.TickSweeps, webfront.TickMaxSeconds, ctx, tickIdentity
				fmt.Fprintf(cmd.OutOrStdout(), "openneko web: an outside scheduler runs the timed work; it calls POST %s\n", webfront.TickPath)
			}
			front := &webfront.Front{
				App:   os.DirFS(dir),
				Gate:  gate,
				API:   api,
				Wake:  wake,
				Ready: &webfront.Ready{DB: pool, Stop: ctx},
			}
			srv := &http.Server{Handler: shared.wrap(front), ReadHeaderTimeout: 10 * time.Second}
			fmt.Fprintf(cmd.OutOrStdout(), "openneko web listening on %s, app from %s\n", ln.Addr(), dir)
			errc := make(chan error, 1)
			go func() { errc <- srv.Serve(ln) }()

			var result error
			select {
			case err := <-errc:
				if !errors.Is(err, http.ErrServerClosed) {
					result = err
				}
			case err := <-doorDone:
				result = fmt.Errorf("the key door stopped: %w", err)
			case err := <-refused:
				result = err
			case <-ctx.Done():
			}
			if external {
				stopTogether(srv, api, runner)
				return result
			}
			shut, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_ = srv.Shutdown(shut)
			stopTurns, cancelTurns := context.WithTimeout(context.Background(), webfront.TurnStopGrace)
			api.StopTurns(stopTurns)
			cancelTurns()
			if runner != nil {
				stopJobs, cancelJobs := context.WithTimeout(context.Background(), jobsStopGrace)
				runner.Stop(stopJobs)
				cancelJobs()
			}
			return result
		},
	}
	cmd.Flags().StringVar(&addr, "addr", envOr("OPENNEKO_WEB_ADDR", webPortAddr()), "Listen address; without OPENNEKO_WEB_ADDR, PORT sets the port on all interfaces")
	cmd.Flags().StringVar(&dir, "dir", envOr("OPENNEKO_WEB_DIR", "apps/web/dist"), "Folder of the built web app, from pnpm --filter @neko/web build:spa")
	cmd.Flags().BoolVar(&runJobs, "jobs", envBool("OPENNEKO_WEB_JOBS", true), "Run the background jobs; false leaves them to another web")
	return cmd
}

const stopGrace = 8 * time.Second

// stopTogether stops the requests, the agent turns and the jobs at once.
func stopTogether(srv *http.Server, api *webfront.API, runner *jobs.Runner) {
	ctx, cancel := context.WithTimeout(context.Background(), stopGrace)
	defer cancel()
	var wg sync.WaitGroup
	wg.Go(func() { _ = srv.Shutdown(ctx) })
	wg.Go(func() {
		turns, cancelTurns := context.WithTimeout(ctx, webfront.TurnStopGrace)
		defer cancelTurns()
		api.StopTurns(turns)
	})
	if runner != nil {
		wg.Go(func() {
			jobsCtx, cancelJobs := context.WithTimeout(ctx, jobsStopGrace)
			defer cancelJobs()
			runner.Stop(jobsCtx)
		})
	}
	wg.Wait()
}

type webLoop struct {
	name  string
	start func(context.Context)
}

// webLoops are the timers that web runs with its jobs on. With an outside
// scheduler, the tick does the work of the timed sweeps; the loops that
// follow a live connection stay.
func webLoops(api *webfront.API, external bool) []webLoop {
	if external {
		return []webLoop{
			{"channel-inbound", api.StartChannelInbound},
			{"knowledge-refresh", api.StartKnowledgeRefresh},
			{"subscription-manager", api.StartSubscriptionManager},
		}
	}
	return []webLoop{
		{"channel-inbound", api.StartChannelInbound},
		{"pack-oauth-refresh", api.StartPackOAuthRefresh},
		{"workflow-scheduler", api.StartWorkflowScheduler},
		{"run-reconcile", api.StartRunReconcile},
		{"knowledge-refresh", api.StartKnowledgeRefresh},
		{"subscription-manager", api.StartSubscriptionManager},
	}
}

// startWebJobs applies the Concurrent jobs setting before the first job can
// take an agent slot.
func startWebJobs(ctx context.Context, api *webfront.API, out, errOut io.Writer, start func() *jobs.Runner) *jobs.Runner {
	if n, err := api.ApplyAgentConcurrency(ctx); err != nil {
		fmt.Fprintf(errOut, "openneko web: the Concurrent jobs setting was not read: %v\n", err)
	} else {
		fmt.Fprintf(out, "openneko web: %d agent turns run at once\n", n)
	}
	api.StartAgentConcurrencyRefresh(ctx, func(format string, args ...any) { fmt.Fprintf(errOut, format+"\n", args...) })
	return start()
}

// openGraphjinStore opens the store of the customer DeepORG configuration
// for the web process, which holds the main database login and the
// secret-key.
func openGraphjinStore(ctx context.Context, pool *pgxpool.Pool, conn db.ConnConfig, secretsDir string) (*gjstore.Store, error) {
	file := strings.TrimSpace(os.Getenv("OPENNEKO_GRAPHJIN_CONFIG"))
	if file == "" {
		return nil, errors.New("OPENNEKO_GRAPHJIN_CONFIG is not set, so this OpenNeko runs no customer DeepORG")
	}
	var orgID string
	if err := pool.QueryRow(ctx, "select id::text from organization order by created_at asc, id asc limit 1").Scan(&orgID); err != nil {
		return nil, fmt.Errorf("find the organization: %w", err)
	}
	store, err := gjstore.Open(ctx, pool, conn, secretsDir, filepath.Dir(file), orgID)
	if err == nil {
		store.ReadState = webfront.DataRoleState()
	}
	return store, err
}

func newWebAPI(gate *webfront.Gate, pool *pgxpool.Pool, appVersion, secretsDir string, stop func(), inserter *jobs.Inserter, trace *webfront.EvalTrace, errOut io.Writer) *webfront.API {
	api := &webfront.API{Gate: gate, DB: pool, Version: appVersion, Development: webfront.Development(), SecretsDir: secretsDir,
		Restart: stop, Jobs: inserter, EvalTrace: trace, MetricsRefresh: jobs.MetricsRefreshOn(), Resolver: net.DefaultResolver,
		ComputerURL: strings.TrimSpace(os.Getenv("OPENNEKO_COMPUTER_URL")), ComputerKey: secretenv.Get("OPENNEKO_COMPUTER_KEY")}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if warning := api.CookieWarning(ctx); warning != "" {
		fmt.Fprintln(errOut, warning)
	}
	return api
}

const schemaCheckTimeout = 10 * time.Second

func envBool(name string, fallback bool) bool {
	if v, err := strconv.ParseBool(strings.TrimSpace(os.Getenv(name))); err == nil {
		return v
	}
	return fallback
}

// startJobs starts the River client, or no client when on is false. A client
// that does not start leaves web serving with its jobs off.
func startJobs(ctx context.Context, on bool, q *jobs.Queue, out, errOut io.Writer) *jobs.Runner {
	if !on {
		fmt.Fprintln(out, "openneko web: background jobs are off (--jobs=false)")
		return nil
	}
	runner, err := q.Start(ctx)
	if err != nil {
		fmt.Fprintf(errOut, "openneko web: background jobs are off: %v\n", err)
		return nil
	}
	return runner
}

// checkSchema refuses to serve a database that lacks a migration of this
// release. A database that cannot be read yet does not stop web.
func checkSchema(ctx context.Context, w io.Writer, q db.Querier) error {
	ctx, cancel := context.WithTimeout(ctx, schemaCheckTimeout)
	defer cancel()
	st, err := (&db.Migrator{FS: assets.MigrationsFS, Dir: "migrations"}).Status(ctx, q)
	if err != nil {
		fmt.Fprintf(w, "openneko web: the migration check did not run: %v\n", err)
		return nil
	}
	if n := len(st.Unknown); n > 0 {
		fmt.Fprintf(w, "openneko web: the database holds %d migration(s) that this release does not know, the last %s. A newer release migrated it.\n", n, st.Unknown[n-1])
	}
	if len(st.Pending) == 0 {
		return nil
	}
	if envTruthy("OPENNEKO_SKIP_MIGRATE") {
		fmt.Fprintf(w, "openneko web: the database lacks %d migration(s), the first %s; OPENNEKO_SKIP_MIGRATE is set, so web starts\n", len(st.Pending), st.Pending[0])
		return nil
	}
	return fmt.Errorf("the database lacks %d migration(s) of this release, the first %s: run `openneko migrate`, then start web again", len(st.Pending), st.Pending[0])
}

func webPortAddr() string {
	if port := os.Getenv("PORT"); port != "" {
		return ":" + port
	}
	return "127.0.0.1:3000"
}
