package cli

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/open-neko/neko/apps/openneko/internal/diagreport"
	"github.com/open-neko/neko/apps/openneko/internal/ownonly"
	"github.com/open-neko/neko/apps/openneko/internal/testsock"
)

func TestDoctorReportHoldsNoSecret(t *testing.T) {
	dir := testsock.Dir(t)
	socket := filepath.Join(dir, "web-admin.sock")
	var gotSalt string
	stop, err := serveWebAdmin(socket, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/admin/diagnosis" {
			http.NotFound(w, r)
			return
		}
		gotSalt = r.URL.Query().Get("salt")
		salt, _ := hex.DecodeString(gotSalt)
		web := diagreport.NewSalt(salt)
		web.Add("OpenNeko", "version", "7.3.2")
		web.Add("Roles", "data", "DeepORG not reachable, at https://erp.acme-fake.example/graphql")
		_ = json.NewEncoder(w).Encode(map[string]any{"sections": web.Sections()})
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	t.Setenv(webAdminSocketEnv, socket)

	cmd := withDoctorReport(&cobra.Command{Use: "doctor", Args: cobra.NoArgs, RunE: func(c *cobra.Command, _ []string) error {
		fmt.Fprintln(c.OutOrStdout(), "database: FAIL — dial postgres://neko:s3cr3t-db-pass@erp.acme-fake.example:5432/x")
		fmt.Fprintln(c.OutOrStdout(), "serverless: missing — NEKO_SECRET_KEY=abcd-fake-key-1234 for jane.doe@acme-fake.example")
		fmt.Fprintln(c.OutOrStdout(), "data: erp.acme-fake.example refused the connection")
		return WithExit(1, nil)
	}})
	out := filepath.Join(t.TempDir(), "report.txt")
	var stdout bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetArgs([]string{"--report", out})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, bad := range []string{"s3cr3t-db-pass", "abcd-fake-key-1234", "jane.doe", "acme-fake", "neko:"} {
		if strings.Contains(text, bad) {
			t.Errorf("the report holds %q:\n%s", bad, text)
		}
	}
	for _, want := range []string{"version: 7.3.2", "doctor found at least one problem", "NEKO_SECRET_KEY=[hidden]"} {
		if !strings.Contains(text, want) {
			t.Errorf("the report lacks %q:\n%s", want, text)
		}
	}
	codes := regexp.MustCompile(`host-[0-9a-f]{6}`).FindAllString(strings.TrimPrefix(text, diagreport.Header), -1)
	if len(codes) != 2 || codes[0] != codes[1] || gotSalt == "" {
		t.Errorf("web and doctor must share host codes: %v", codes)
	}
	if err := ownonly.Verify(out); err != nil {
		t.Error(err)
	}
	if !strings.Contains(stdout.String(), "sent it nowhere") || strings.Contains(stdout.String(), "FAIL") {
		t.Errorf("stdout %q", stdout.String())
	}
}

func TestLogProblemsKeepsTheLastErrorLines(t *testing.T) {
	dir := t.TempDir()
	var lines []string
	for i := range 50 {
		lines = append(lines, fmt.Sprintf("%s info: step %d", time.Now().Format(time.RFC3339), i))
		lines = append(lines, fmt.Sprintf("error: step %d failed", i))
	}
	if err := os.WriteFile(filepath.Join(dir, "web.log"), []byte(strings.Join(lines, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	got := logProblems([]string{filepath.Join(dir, "web.log"), filepath.Join(dir, "missing.log")})
	if len(got) != reportLogLines || got[len(got)-1] != "web: error: step 49 failed" {
		t.Fatalf("%d lines, last %q", len(got), got[len(got)-1])
	}
}
