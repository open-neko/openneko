package releasefeed

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const body = "## [7.4.0](https://github.com/open-neko/openneko/compare/v7.3.2...v7.4.0) (2026-12-20)\n\n\n### Features\n\n" +
	"* **actions:** name people and sources ([350e012](https://github.com/open-neko/openneko/commit/350e012aea))\n" +
	"* **db:** add the release notice table ([ebdb617](https://github.com/open-neko/openneko/commit/ebdb6170))\n" +
	"* <script>alert(1)</script>read <a href=\"javascript:x\">this</a> at https://evil.example/x\n"

func release(t *testing.T, fields map[string]any) []byte {
	t.Helper()
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestParseGitHubRelease(t *testing.T) {
	r, err := Parse(release(t, map[string]any{"tag_name": "v7.4.0", "name": "v7.4.0", "body": body, "published_at": "2026-12-20T10:00:00Z"}))
	if err != nil {
		t.Fatal(err)
	}
	if r.Version != "7.4.0" || r.Security || !r.DatabaseChanges || r.PublishedAt != "2026-12-20T10:00:00Z" {
		t.Fatalf("release %+v", r)
	}
	joined := strings.Join(r.Summary, "\n")
	for _, bad := range []string{"http", "<", ">", "](", "350e012", "**", "javascript"} {
		if strings.Contains(joined, bad) {
			t.Errorf("the summary holds %q:\n%s", bad, joined)
		}
	}
	if r.Summary[0] != "Features" || r.Summary[1] != "• Name people and sources" {
		t.Errorf("summary %q", r.Summary)
	}
}

func TestParseSecurityAndCaps(t *testing.T) {
	long := "### Security\n" + strings.Repeat("* **auth:** fix a hole in the sign-in path\n", 40)
	r, err := Parse(release(t, map[string]any{"tag_name": "7.4.1", "body": long}))
	if err != nil {
		t.Fatal(err)
	}
	if !r.Security || r.DatabaseChanges {
		t.Fatalf("release %+v", r)
	}
	if len(r.Summary) > maxSummaryLine+1 || r.Summary[len(r.Summary)-1] != "…" {
		t.Fatalf("the summary must stop at the cap: %d lines", len(r.Summary))
	}
	r, _ = Parse(release(t, map[string]any{"tag_name": "7.4.2", "body": "", "security": true, "database_changes": true}))
	if !r.Security || !r.DatabaseChanges {
		t.Fatalf("the feed flags must win: %+v", r)
	}
}

func TestParseRefusesPreReleases(t *testing.T) {
	for _, f := range []map[string]any{
		{"tag_name": "v7.4.0-rc.1"},
		{"tag_name": "v7.4.0", "prerelease": true},
		{"tag_name": "v7.4.0", "draft": true},
		{"tag_name": "latest"},
	} {
		if _, err := Parse(release(t, f)); err == nil {
			t.Errorf("%v must not parse", f)
		}
	}
}

func TestNewerThan(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"7.4.0", "7.3.2", true}, {"v7.3.10", "7.3.9", true}, {"8.0.0", "7.99.99", true},
		{"7.3.2", "7.3.2", false}, {"7.3.1", "7.3.2", false}, {"7.4.0", "0.0.0-dev", true},
		{"7.4.0", "7.4.0-rc.1", true}, {"7.4.0", "dev", false}, {"x", "7.0.0", false},
	} {
		if got := NewerThan(c.a, c.b); got != c.want {
			t.Errorf("NewerThan(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

func TestFetchSendsNothingAboutTheInstall(t *testing.T) {
	var got *http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		_, _ = w.Write([]byte(`{"tag_name":"v7.4.0"}`))
	}))
	defer srv.Close()
	raw, err := Fetch(context.Background(), srv.URL+"/feed")
	if err != nil || !strings.Contains(string(raw), "7.4.0") {
		t.Fatalf("fetch %q %v", raw, err)
	}
	if got.Method != http.MethodGet || got.URL.RawQuery != "" || got.Header.Get("User-Agent") != UserAgent || got.Header.Get("Cookie") != "" {
		t.Fatalf("request %s %s %v", got.Method, got.URL, got.Header)
	}
	for name := range got.Header {
		switch name {
		case "User-Agent", "Accept", "Accept-Encoding":
		default:
			t.Errorf("the check sends the header %s", name)
		}
	}
}

func TestFetchFileAndSwitch(t *testing.T) {
	p := filepath.Join(t.TempDir(), "feed.json")
	if err := os.WriteFile(p, []byte(`{"tag_name":"v9.0.0"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, address := range []string{"file://" + p, "file:///" + strings.TrimPrefix(filepath.ToSlash(p), "/")} {
		raw, err := Fetch(context.Background(), address)
		if err != nil || !strings.Contains(string(raw), "9.0.0") {
			t.Fatalf("file feed %s: %q %v", address, raw, err)
		}
	}
	if _, err := Fetch(context.Background(), "ftp://mirror/feed"); err == nil {
		t.Fatal("an ftp feed must fail")
	}
	env := func(v string) func(string) string { return func(string) string { return v } }
	if On(env("off")) || !On(env("")) || Address(env("")) != DefaultURL || Address(env("file:///x")) != "file:///x" {
		t.Fatal("switch or address")
	}
}
