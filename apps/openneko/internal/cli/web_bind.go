package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/spf13/cobra"

	"github.com/open-neko/neko/apps/openneko/internal/compose"
	"github.com/open-neko/neko/apps/openneko/internal/config"
	"github.com/open-neko/neko/apps/openneko/internal/db"
	"github.com/open-neko/neko/apps/openneko/internal/llm"
	"github.com/open-neko/neko/apps/openneko/internal/statestore"
	"github.com/open-neko/neko/apps/openneko/internal/webfront"
)

func loopbackHost(host string) bool { return webfront.LoopbackHost(host) }

// webExposed is true when other computers can reach web. In a container the
// published address, when set, decides; else the listen address does.
func webExposed(listen string, inContainer bool, published string) bool {
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		return true
	}
	if p := strings.TrimSpace(published); inContainer && p != "" {
		host = p
	}
	return !loopbackHost(host)
}

// webReachable is true when other computers reach the whole install: by its
// listen or published address, or by a public URL or an app URL in the
// environment, as through a reverse proxy. For the demo, only the address
// counts.
func webReachable(listen string, inContainer bool, published, publicURL, appURL string, demo bool) bool {
	if webExposed(listen, inContainer, published) {
		return true
	}
	return !demo && (webfront.ReachableURL(publicURL) || webfront.ReachableURL(appURL))
}

// webGate is the request gate of web. On a loopback address it judges each
// request, except for the demo.
func webGate(secretsDir string, pool *pgxpool.Pool, reachable, demo, inContainer bool, setupKey string) *webfront.Gate {
	return &webfront.Gate{SecretsDir: secretsDir, DB: pool, Exposed: reachable, CheckRequests: !reachable && !demo,
		PeerUnknown: inContainer, SetupKey: setupKey, WrongKeyDelay: webfront.SetupWrongDelay}
}

// webAccessNote is the start line that tells who can open web, or "".
func webAccessNote(reachable, demo, live bool) string {
	switch {
	case reachable || live:
		return ""
	case demo:
		return "openneko web: WARNING: this demo is open to anyone who can reach its address, and each visitor acts as the administrator."
	}
	return "openneko web: until sign-in is on, people on other computers need the setup key. Run `openneko setup-key` on this computer to see it."
}

const (
	setupKeyElsewhere = "This OpenNeko is open to other computers, so its setup key is not kept here. The person who installed OpenNeko keeps the key: in the secret store of the cloud install, or in the start settings of the server."
	setupKeyNotYet    = "This OpenNeko has no setup key yet. Start OpenNeko once, then run this command again."
	setupKeyDemo      = "This demo needs no setup key on this computer."
)

func newSetupKeyCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "setup-key",
		Short: "Show the setup key that lets people on other computers open OpenNeko until sign-in is on",
		Long: `Shows the setup key of an install on this computer that listens on a
loopback address. People on other computers enter this key until sign-in
is on. OpenNeko makes the key at its first start.

An install that other computers can reach, or that keeps its settings in a
shared store, uses the key that the person who installed it chose. That
person keeps it in the secret store of the cloud install (for example the
setup-key secret), or in the start settings of the server (OPENNEKO_SETUP_KEY).
This command does not show that key.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if code, proxied := MaybeProxyToWeb(cmd); proxied {
				return WithExit(code, nil)
			}
			outside, demo := setupKeyOutside(cmd.Context())
			message := ""
			switch {
			case outside:
				message = setupKeyElsewhere
			case demo:
				message = setupKeyDemo
			default:
				key, err := webfront.SavedLocalSetupKey(config.Dir(""))
				if err != nil {
					return err
				}
				if key != "" {
					_, err = fmt.Fprintln(cmd.OutOrStdout(), key)
					return err
				}
				message = setupKeyNotYet
			}
			fmt.Fprintln(cmd.ErrOrStderr(), message)
			return WithExit(1, nil)
		},
	}
}

// setupKeyOutside is true when web takes its setup key from its start
// settings: other computers reach the install, or it keeps its settings in
// the shared store. demo is true for the demo on a loopback address.
func setupKeyOutside(ctx context.Context) (outside, demo bool) {
	if strings.EqualFold(strings.TrimSpace(os.Getenv(statestore.ModeEnv)), "shared") {
		return true, false
	}
	inContainer := llm.InContainer()
	listen := strings.TrimSpace(os.Getenv("OPENNEKO_WEB_ADDR"))
	if listen == "" {
		listen = webPortAddr()
		if settings, ok, err := loadCurrentInstallation(); err == nil && ok && settings.Native() {
			listen = net.JoinHostPort(settings.WebBindAddress, strconv.Itoa(settings.WebPort))
		}
	}
	if !inContainer && webExposed(listen, false, "") && !signInLiveHere(ctx) {
		listen = "127.0.0.1:0"
	}
	demo = webfront.DemoStack()
	if webReachable(listen, inContainer, os.Getenv(webPublishedAddressEnv), os.Getenv("OPENNEKO_PUBLIC_URL"), os.Getenv("OPENNEKO_APP_URL"), demo) {
		return true, false
	}
	return false, demo
}

func signInLive(ctx context.Context, pool *pgxpool.Pool) bool {
	return (&webfront.Gate{SecretsDir: config.Dir(""), DB: pool}).Status(ctx).Live()
}

// webListenAddr keeps web on the loopback address while no sign-in provider
// is live, because every request then acts as the first admin. An address
// from the command line is refused; a configured one waits for sign-in.
func webListenAddr(addr string, fromFlag, live, inContainer bool) (string, string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", "", fmt.Errorf("--addr %q: %w", addr, err)
	}
	if live || inContainer || loopbackHost(host) {
		return addr, "", nil
	}
	local := net.JoinHostPort("127.0.0.1", port)
	if fromFlag {
		return "", "", fmt.Errorf("sign-in is not set up, so web listens on loopback only: set up sign-in at http://%s first, then start web on %s", net.JoinHostPort("localhost", port), addr)
	}
	return local, fmt.Sprintf("openneko web: sign-in is not set up, so web listens on %s only; set up sign-in at http://%s, then restart OpenNeko to listen on %s", local, net.JoinHostPort("localhost", port), addr), nil
}

func signInLiveHere(ctx context.Context) bool {
	conn, err := defaultConn()
	if err != nil {
		return false
	}
	pool, err := db.Open(ctx, conn, "openneko sign-in-state", defaultConn)
	if err != nil {
		return false
	}
	defer pool.Close()
	return signInLive(ctx, pool)
}

func newSignInStateCmd() *cobra.Command {
	return &cobra.Command{
		Use:    "sign-in-state",
		Short:  "Print on when a sign-in provider is live, else off",
		Args:   cobra.NoArgs,
		Hidden: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			state := "off"
			if signInLiveHere(cmd.Context()) {
				state = "on"
			}
			_, err := fmt.Fprintln(cmd.OutOrStdout(), state)
			return err
		},
	}
}

var dockerSignInState = func(ctx context.Context, sup *compose.Supervisor, project string, files, runFlags []string) (string, error) {
	var out bytes.Buffer
	args := append(append([]string{"run", "--rm", "--no-deps", "-T"}, runFlags...), "web", "openneko", "sign-in-state")
	if _, err := sup.RunIO(ctx, project, files, args, nil, &out, os.Stderr); err != nil {
		return "", err
	}
	lines := strings.Fields(out.String())
	if len(lines) == 0 {
		return "", nil
	}
	return lines[len(lines)-1], nil
}

// publishWebForSignIn publishes the web port of a Docker install on
// 127.0.0.1 while no sign-in provider is live. It returns a function that
// puts OPENNEKO_WEB_BIND_ADDRESS back.
func publishWebForSignIn(ctx context.Context, out io.Writer, sup *compose.Supervisor, project string, files, runFlags []string) (func(), error) {
	keep := func() {}
	bind := strings.TrimSpace(os.Getenv("OPENNEKO_WEB_BIND_ADDRESS"))
	if bind == "" {
		bind = "0.0.0.0"
	}
	if loopbackHost(bind) {
		return keep, nil
	}
	state, err := dockerSignInState(ctx, sup, project, files, runFlags)
	if err != nil {
		return keep, err
	}
	if state == "on" {
		return keep, nil
	}
	previous, had := os.LookupEnv("OPENNEKO_WEB_BIND_ADDRESS")
	if err := os.Setenv("OPENNEKO_WEB_BIND_ADDRESS", "127.0.0.1"); err != nil {
		return keep, err
	}
	port := envOr("OPENNEKO_PORT", "3000")
	fmt.Fprintf(out, "Sign-in is not set up, so OpenNeko publishes the web port on 127.0.0.1:%s only. Set up sign-in at http://localhost:%s, then run `openneko start` again to publish it on %s.\n", port, port, bind)
	return func() {
		if had {
			_ = os.Setenv("OPENNEKO_WEB_BIND_ADDRESS", previous)
		} else {
			_ = os.Unsetenv("OPENNEKO_WEB_BIND_ADDRESS")
		}
	}, nil
}
