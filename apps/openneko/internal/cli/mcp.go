package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/open-neko/neko/apps/openneko/internal/webfront"
)

const (
	mcpClientName    = "openneko"
	mcpEndpointPath  = "/api/v1/mcp"
	mcpDefaultServer = "http://localhost:3000"
	mcpWaitsForOwner = "this OpenNeko waits for its owner to finish the setup. Open OpenNeko in the browser, enter the setup key, and turn on sign-in under Admin → Settings. Then run this command again"
)

var (
	mcpLookPath   = exec.LookPath
	mcpRun        = runMCPClientCommand
	mcpHTTPClient = &http.Client{Timeout: 10 * time.Second}
)

func runMCPClientCommand(ctx context.Context, out io.Writer, name string, args ...string) error {
	c := exec.CommandContext(ctx, name, args...)
	c.Stdout, c.Stderr = out, out
	return c.Run()
}

func newMCPCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Connect an AI client to the MCP endpoint of an OpenNeko server",
	}
	cmd.AddCommand(newMCPAddCmd())
	return cmd
}

func newMCPAddCmd() *cobra.Command {
	var project bool
	cmd := &cobra.Command{
		Use:   "add [client] [server-url]",
		Short: "Add OpenNeko to Claude Code or OpenAI Codex",
		Long: `Add the MCP endpoint of an OpenNeko server to an AI client.

Defaults:
  client: claude (claude, codex or all)
  server: ` + mcpDefaultServer + `

Examples:
  openneko mcp add
  openneko mcp add claude https://openneko.example.com
  openneko mcp add all

The client talks to the server over HTTP. When the server has sign-in, the
client opens a browser for you the first time.`,
		Args: cobra.MaximumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, server := splitMCPAddArgs(args)
			endpoint, err := mcpEndpoint(server)
			if err != nil {
				return err
			}
			clients, err := mcpClients(client)
			if err != nil {
				return err
			}
			signIn, err := probeMCPEndpoint(cmd.Context(), endpoint)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			for _, c := range clients {
				if _, err := mcpLookPath(c); err != nil {
					return fmt.Errorf("the %s command is not in PATH; install it, or name another client", c)
				}
				if err := addMCPClient(cmd.Context(), out, c, endpoint, project); err != nil {
					return fmt.Errorf("%s: %w", c, err)
				}
				fmt.Fprintf(out, "Added OpenNeko (%s) to %s.\n", endpoint, c)
			}
			if signIn {
				fmt.Fprintln(out, "This server has sign-in. The client opens a browser for you at the first use.")
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&project, "project", false, "Claude Code: add for this folder only, not for all folders")
	return cmd
}

func splitMCPAddArgs(args []string) (client, server string) {
	for _, a := range args {
		if strings.Contains(a, "://") || strings.Contains(a, ":") || strings.Contains(a, ".") {
			server = a
		} else {
			client = a
		}
	}
	return client, server
}

func mcpClients(client string) ([]string, error) {
	switch strings.ToLower(strings.TrimSpace(client)) {
	case "", "claude":
		return []string{"claude"}, nil
	case "codex":
		return []string{"codex"}, nil
	case "all":
		return []string{"claude", "codex"}, nil
	}
	return nil, fmt.Errorf("unknown client %q (valid: claude, codex, all)", client)
}

// mcpEndpoint turns a server address into the address of its MCP endpoint.
func mcpEndpoint(server string) (string, error) {
	server = strings.TrimSpace(server)
	if server == "" {
		server = mcpDefaultServer
	}
	if !strings.Contains(server, "://") {
		server = "https://" + server
	}
	u, err := url.Parse(server)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("%q is not a server address", server)
	}
	u.RawQuery, u.Fragment = "", ""
	u.Path = strings.TrimRight(u.Path, "/")
	if !strings.HasSuffix(u.Path, mcpEndpointPath) {
		u.Path += mcpEndpointPath
	}
	return u.String(), nil
}

// probeMCPEndpoint checks that the endpoint answers. signIn is true when the
// server asks the client to sign in with OAuth.
func probeMCPEndpoint(ctx context.Context, endpoint string) (signIn bool, err error) {
	body := []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"openneko-cli","version":"0"}}}`)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	res, err := mcpHTTPClient.Do(req)
	if err != nil {
		return false, fmt.Errorf("OpenNeko does not answer at %s: %w\nStart OpenNeko, or give the address of your server", endpoint, err)
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusUnauthorized:
		if strings.Contains(strings.ToLower(res.Header.Get("WWW-Authenticate")), "resource_metadata=") {
			return true, nil
		}
		var refusal struct {
			Code string `json:"code"`
		}
		if json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&refusal) == nil && refusal.Code == webfront.SetupKeyNeeded {
			return false, errors.New(mcpWaitsForOwner)
		}
		return false, errors.New("this server asks for sign-in but offers no OAuth; upgrade OpenNeko on the server")
	case res.StatusCode == http.StatusNotFound:
		return false, fmt.Errorf("no MCP endpoint at %s; is this an OpenNeko server?", endpoint)
	case res.StatusCode >= 500:
		return false, fmt.Errorf("the server answered HTTP %d at %s", res.StatusCode, endpoint)
	}
	return false, nil
}

func addMCPClient(ctx context.Context, out io.Writer, client, endpoint string, project bool) error {
	if client == "codex" {
		_ = mcpRun(ctx, io.Discard, "codex", "mcp", "remove", mcpClientName)
		return mcpRun(ctx, out, "codex", "mcp", "add", mcpClientName, "--url", endpoint)
	}
	scope := "user"
	if project {
		scope = "local"
	}
	_ = mcpRun(ctx, io.Discard, "claude", "mcp", "remove", "--scope", scope, mcpClientName)
	return mcpRun(ctx, out, "claude", "mcp", "add", "--transport", "http", "--scope", scope, mcpClientName, endpoint)
}
