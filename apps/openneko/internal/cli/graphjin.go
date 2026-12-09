package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"github.com/open-neko/neko/apps/openneko/internal/compose"
	"github.com/open-neko/neko/apps/openneko/internal/dockerproxy"
	"github.com/open-neko/neko/apps/openneko/internal/gjhost"
	"github.com/open-neko/neko/apps/openneko/internal/gjstore"
)

func newGraphjinServeCmd() *cobra.Command {
	var file, addr string
	var asChild bool
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Run only the customer DeepORG, as openneko serve runs it",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if file == "" {
				return fmt.Errorf("--config is required")
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			if asChild {
				stdin := bufio.NewReader(os.Stdin)
				if err := setHandedEnv(stdin); err != nil {
					return err
				}
				go func() {
					_, _ = io.Copy(io.Discard, stdin)
					stop()
				}()
				return gjhost.Serve(ctx, file, addr, gjhost.StoreFromEnv(), cmd.ErrOrStderr())
			}
			return (&gjhost.Supervisor{ConfigFile: file, Addr: addr, Log: cmd.ErrOrStderr(), Command: gjhost.SelfCommand(file), Secrets: gjhost.ChildSecrets(os.Environ())}).Run(ctx)
		},
	}
	cmd.Flags().StringVar(&file, "config", os.Getenv("OPENNEKO_GRAPHJIN_CONFIG"), "Customer DeepORG config file (agentic.yml)")
	cmd.Flags().StringVar(&addr, "addr", envOr("OPENNEKO_GRAPHJIN_ADDR", "127.0.0.1:8080"), "Listen address")
	cmd.Flags().BoolVar(&asChild, "child", false, "Run one engine and exit when stdin closes; the supervisor uses it")
	_ = cmd.Flags().MarkHidden("child")
	return cmd
}

// setHandedEnv sets the variables of the line that the supervisor writes
// first on the child's stdin. A variable set here is not in the environment
// block that the OS shows to another process; DeepORG reads it through
// os.Getenv.
func setHandedEnv(r *bufio.Reader) error {
	line, err := r.ReadBytes('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("read the DeepORG secrets on stdin: %w", err)
	}
	var values map[string]string
	if err := json.Unmarshal(line, &values); err != nil {
		return fmt.Errorf("read the DeepORG secrets on stdin: %w", err)
	}
	clear(line)
	for k, v := range values {
		if err := os.Setenv(k, v); err != nil {
			return err
		}
	}
	return nil
}

func newGraphjinCheckCmd() *cobra.Command {
	var file string
	cmd := &cobra.Command{
		Use:   "check",
		Short: "Load a DeepORG config file as an import does and print what is wrong",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if file == "" {
				return fmt.Errorf("--config is required")
			}
			text, err := os.ReadFile(file)
			if err != nil {
				return err
			}
			dir := filepath.Dir(file)
			imported, err := gjstore.Import(text, dir)
			if err == nil {
				err = gjhost.CheckStored(string(imported.Document), "c2VjcmV0LXNlY3JldC1zZWNyZXQtc2VjcmV0LXNlY3JldA==", dir)
			}
			if err != nil {
				fmt.Fprintf(cmd.OutOrStdout(), "%s: not valid for DeepORG %s: %v\n", file, gjhost.Version(), err)
				return WithExit(1, nil)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s: valid for DeepORG %s\n", file, gjhost.Version())
			return nil
		},
	}
	cmd.Flags().StringVar(&file, "config", os.Getenv("OPENNEKO_GRAPHJIN_CONFIG"), "DeepORG config file to check")
	return cmd
}

func newGraphjinStatusCmd() *cobra.Command {
	var file string
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Print the state of the customer DeepORG that openneko serve runs",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if file == "" {
				return fmt.Errorf("--config is required")
			}
			st, err := gjhost.ReadState(file)
			if err != nil {
				return fmt.Errorf("no DeepORG state beside %s: %w", file, err)
			}
			fmt.Fprintln(cmd.OutOrStdout(), describeGraphjinState(st))
			if st.State != gjhost.StateRunning {
				return WithExit(1, nil)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&file, "config", os.Getenv("OPENNEKO_GRAPHJIN_CONFIG"), "Customer DeepORG config file (agentic.yml)")
	return cmd
}

func describeGraphjinState(st gjhost.State) string {
	line := fmt.Sprintf("DeepORG %s since %s", st.State, st.Since.Format(time.RFC3339))
	if st.Restarts > 0 {
		line += fmt.Sprintf(", %d restarts", st.Restarts)
	}
	if st.Reason != "" {
		line += ": " + st.Reason
	}
	return line
}

func newGraphjinCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "graphjin", Short: "Manage the customer DeepORG configuration"}
	cmd.AddCommand(newGraphjinServeCmd(), newGraphjinStatusCmd(), &cobra.Command{
		Use:   "version",
		Short: "Print the DeepORG version linked into this binary",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, _ []string) {
			fmt.Fprintf(cmd.OutOrStdout(), "DeepORG %s\n", gjhost.Version())
		},
	})
	cmd.AddCommand(newGraphjinCheckCmd(), newGraphjinGetCmd(), newGraphjinPutCmd(), &cobra.Command{
		Use:   "import <customer-config.yml|->",
		Short: "Import customer sources, tables, and relationships into the running instance",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var input []byte
			var err error
			if args[0] == "-" {
				input, err = io.ReadAll(cmd.InOrStdin())
			} else {
				input, err = os.ReadFile(args[0])
			}
			if err != nil {
				return err
			}
			dir := "."
			if args[0] != "-" {
				dir = filepath.Dir(args[0])
			}
			if input, err = gjstore.InlineSourceFiles(input, dir); err != nil {
				return err
			}
			update, err := graphjinImportUpdate(input)
			if err != nil {
				return err
			}
			if done, err := graphjinInWeb(cmd, "import", []string{"-"}, input); done {
				return err
			}
			if _, err := requestWebAdminAPI(cmd.Context(), "graphjin import", http.MethodPost, "/admin/graphjin/import", json.RawMessage(update), nil); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "DeepORG configuration imported")
			return nil
		},
	})
	return cmd
}

// graphjinInWeb runs `openneko graphjin <name>` in the web container of a
// Docker install, where the web admin socket is. done is false when this
// process must make the call itself.
func graphjinInWeb(cmd *cobra.Command, name string, args []string, stdin []byte) (done bool, err error) {
	if os.Getenv(dockerproxy.EnvMarker) == "1" {
		return false, nil
	}
	settings, installed, err := loadCurrentInstallation()
	if err != nil {
		return true, err
	}
	if !installed || compose.Mode(settings.Mode) != compose.ModeProd {
		return true, fmt.Errorf("graphjin %s requires a selected production installation", name)
	}
	code, proxied := MaybeProxyToWeb(cmd, func(container string) int {
		process := exec.CommandContext(cmd.Context(), "docker", append([]string{"exec", "-i", "-e", dockerproxy.EnvMarker + "=1",
			container, "openneko", "graphjin", name}, args...)...)
		process.Stdin = bytes.NewReader(stdin)
		process.Stdout = cmd.OutOrStdout()
		process.Stderr = cmd.ErrOrStderr()
		if err := process.Run(); err != nil {
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				return exit.ExitCode()
			}
			fmt.Fprintf(cmd.ErrOrStderr(), "openneko: graphjin %s: %v\n", name, err)
			return 1
		}
		return 0
	})
	if !proxied {
		return false, nil
	}
	if code != 0 {
		return true, WithExit(code, nil)
	}
	return true, nil
}

// newGraphjinGetCmd prints the stored configuration with its secrets, for
// an operator who edits it by hand.
func newGraphjinGetCmd() *cobra.Command {
	var out string
	cmd := &cobra.Command{
		Use:   "get",
		Short: "Print the stored DeepORG configuration, with its secrets",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if info, err := os.Stdout.Stat(); out == "" && err == nil && info.Mode()&os.ModeCharDevice != 0 {
				return errors.New("the configuration holds source logins; give --out <file>, or send the output to a pipe")
			}
			var doc struct {
				Document string `json:"document"`
			}
			if out != "" {
				var buf bytes.Buffer
				saved := cmd.OutOrStdout()
				cmd.SetOut(&buf)
				done, err := graphjinInWeb(cmd, "get", nil, nil)
				cmd.SetOut(saved)
				if err != nil {
					return err
				}
				if !done {
					if _, err := requestWebAdminAPI(cmd.Context(), "graphjin get", http.MethodGet, "/admin/graphjin/document", nil, &doc); err != nil {
						return err
					}
					buf.WriteString(doc.Document)
				}
				if err := os.WriteFile(out, buf.Bytes(), 0o600); err != nil {
					return err
				}
				fmt.Fprintf(cmd.ErrOrStderr(), "wrote %s; it holds source logins, so delete it after `openneko graphjin put`\n", out)
				return nil
			}
			if done, err := graphjinInWeb(cmd, "get", nil, nil); done {
				return err
			}
			if _, err := requestWebAdminAPI(cmd.Context(), "graphjin get", http.MethodGet, "/admin/graphjin/document", nil, &doc); err != nil {
				return err
			}
			_, err := io.WriteString(cmd.OutOrStdout(), doc.Document)
			return err
		},
	}
	cmd.Flags().StringVar(&out, "out", "", "Write the configuration to this file, mode 0600")
	return cmd
}

// newGraphjinPutCmd replaces the stored configuration with a file.
func newGraphjinPutCmd() *cobra.Command {
	var reason string
	cmd := &cobra.Command{
		Use:   "put <config.yml|->",
		Short: "Replace the stored DeepORG configuration and wait until DeepORG serves it",
		Long: "Replace the stored DeepORG configuration with a file from `openneko graphjin get`.\n" +
			"OpenNeko checks the file, stores it and waits until DeepORG serves it.\n" +
			"When DeepORG cannot load it, OpenNeko puts the old configuration back.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var input []byte
			var err error
			if args[0] == "-" {
				input, err = io.ReadAll(cmd.InOrStdin())
			} else {
				input, err = os.ReadFile(args[0])
			}
			if err != nil {
				return err
			}
			if done, err := graphjinInWeb(cmd, "put", []string{"--reason", reason, "-"}, input); done {
				return err
			}
			var res struct {
				Version string `json:"version"`
				Changed bool   `json:"changed"`
			}
			body := map[string]string{"document": string(input), "reason": reason}
			if _, err := requestWebAdminAPI(cmd.Context(), "graphjin put", http.MethodPut, "/admin/graphjin/document", body, &res); err != nil {
				return err
			}
			if !res.Changed {
				fmt.Fprintln(cmd.OutOrStdout(), "the stored DeepORG configuration is the same; nothing changed")
				return nil
			}
			fmt.Fprintf(cmd.OutOrStdout(), "DeepORG serves the new configuration, version %s\n", res.Version)
			return nil
		},
	}
	cmd.Flags().StringVar(&reason, "reason", "edit by the operator", "Why, in a few words; the history shows it")
	return cmd
}

func graphjinImportUpdate(input []byte) ([]byte, error) {
	var document yaml.Node
	if err := yaml.Unmarshal(input, &document); err != nil {
		return nil, fmt.Errorf("invalid DeepORG YAML: %w", err)
	}
	if len(document.Content) != 1 || document.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("DeepORG import must be a YAML object")
	}
	var sections map[string]any
	if err := document.Decode(&sections); err != nil {
		return nil, err
	}
	if len(sections) == 0 {
		return nil, fmt.Errorf("DeepORG import is empty")
	}
	update := make(map[string]any, len(sections))
	for key, value := range sections {
		switch key {
		case "sources", "tables", "relationships":
			items, ok := value.([]any)
			if !ok {
				return nil, fmt.Errorf("DeepORG %s must be a list", key)
			}
			if key == "sources" {
				key = "update_sources"
			}
			update[key] = items
		default:
			return nil, fmt.Errorf("DeepORG import cannot change managed setting %q; use a file containing only sources, tables, and relationships", strings.TrimSpace(key))
		}
	}
	return json.Marshal(update)
}
