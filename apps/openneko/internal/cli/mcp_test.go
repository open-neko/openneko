package cli

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMCPEndpoint(t *testing.T) {
	for in, want := range map[string]string{
		"":                                    "http://localhost:3000/api/v1/mcp",
		"neko.example.com":                    "https://neko.example.com/api/v1/mcp",
		"http://localhost:3000/":              "http://localhost:3000/api/v1/mcp",
		"https://neko.example.com/api/v1/mcp": "https://neko.example.com/api/v1/mcp",
		"https://example.com/neko/?x=1":       "https://example.com/neko/api/v1/mcp",
	} {
		if got, err := mcpEndpoint(in); err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", in, got, err, want)
		}
	}
	if _, err := mcpEndpoint("ftp://x"); err == nil {
		t.Error("ftp passed")
	}
}

func TestMCPAdd(t *testing.T) {
	status, challenge := http.StatusOK, ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != mcpEndpointPath {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if challenge != "" {
			w.Header().Set("WWW-Authenticate", challenge)
		}
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	var calls []string
	keepLook, keepRun := mcpLookPath, mcpRun
	mcpLookPath = func(name string) (string, error) { return "/bin/" + name, nil }
	mcpRun = func(_ context.Context, _ io.Writer, name string, args ...string) error {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return nil
	}
	t.Cleanup(func() { mcpLookPath, mcpRun = keepLook, keepRun })
	run := func(args ...string) (string, error) {
		calls = nil
		cmd := newMCPCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(append([]string{"add"}, args...))
		err := cmd.Execute()
		return out.String(), err
	}
	endpoint := srv.URL + mcpEndpointPath

	out, err := run("all", srv.URL)
	want := []string{
		"claude mcp remove --scope user openneko",
		"claude mcp add --transport http --scope user openneko " + endpoint,
		"codex mcp remove openneko",
		"codex mcp add openneko --url " + endpoint,
	}
	if err != nil || strings.Join(calls, "\n") != strings.Join(want, "\n") || strings.Contains(out, "sign-in") {
		t.Fatalf("%v\n%s\n%s", err, strings.Join(calls, "\n"), out)
	}

	status, challenge = http.StatusUnauthorized, `Bearer resource_metadata="`+srv.URL+`/.well-known/oauth-protected-resource/api/v1/mcp"`
	out, err = run(srv.URL, "--project")
	if err != nil || len(calls) != 2 || !strings.Contains(calls[1], "--scope local") || !strings.Contains(out, "opens a browser") {
		t.Fatalf("%v %v %s", err, calls, out)
	}

	challenge = "Bearer"
	if _, err = run(srv.URL); err == nil || len(calls) != 0 {
		t.Fatalf("a server with no OAuth: %v %v", err, calls)
	}
	if _, err = run("cursor", srv.URL); err == nil {
		t.Fatal("unknown client passed")
	}
}
