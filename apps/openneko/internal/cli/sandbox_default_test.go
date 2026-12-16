package cli

import (
	"bytes"
	"context"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/open-neko/neko/apps/openneko/internal/compose"
	"github.com/open-neko/neko/apps/openneko/internal/config"
)

const handMadeSandboxOverride = `services:
  openneko-sandbox:
    image: ghcr.io/open-neko/neko-sandbox:${OPENNEKO_VERSION}
    environment:
      OPENNEKO_SANDBOX_KEY: ${OPENNEKO_SANDBOX_KEY}
    networks: [openneko-sandbox]
  web:
    environment:
      OPENNEKO_SANDBOX_URL: unix:///run/openneko-sandbox/sandbox.sock
networks:
  openneko-sandbox:
    internal: true
`

func demoFiles(t *testing.T, sup *compose.Supervisor) string {
	t.Helper()
	files, err := stackFiles(context.Background(), sup, compose.ModeDemo, "openneko-demo")
	if err != nil {
		t.Fatal(err)
	}
	return materializedNames(files)
}

func writeOperatorOverride(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(config.Dir(""), "compose.override.yml")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestStackStartsTheBuiltInSandboxWithAKeyItMakes(t *testing.T) {
	sup := isolateStackDatabase(t)
	if got := demoFiles(t, sup); got != "core.yml,bundled-db.yml,demo.yml,sandbox.yml,computer.yml" {
		t.Fatalf("files = %s", got)
	}
	key := os.Getenv(compose.SandboxKeyEnv)
	if raw, err := hex.DecodeString(key); err != nil || len(raw) < 32 {
		t.Fatalf("compose gets no random key of 32 bytes: %d characters", len(key))
	}
	t.Setenv(compose.SandboxKeyEnv, "")
	files, err := allStackFiles(sup)
	if err != nil {
		t.Fatal(err)
	}
	if got := materializedNames(files); got != "core.yml,bundled-db.yml,demo.yml,sandbox.yml,computer.yml" {
		t.Fatalf("stop, status and logs see other files than start: %s", got)
	}
	if os.Getenv(compose.SandboxKeyEnv) != key {
		t.Fatal("a later command got another key")
	}
	reasons, err := sandboxRoutesOut(files)
	if err != nil || len(reasons) != 0 {
		t.Fatalf("the built-in sandbox has a route out: %v %v", reasons, err)
	}
	var notice bytes.Buffer
	noteSandboxSkip(&notice, sup)
	if notice.Len() != 0 {
		t.Fatalf("a start with the sandbox printed %q", notice.String())
	}
}

func TestHandMadeSandboxKeepsItsServicesAndItsKey(t *testing.T) {
	sup := isolateStackDatabase(t)
	path := writeOperatorOverride(t, handMadeSandboxOverride)
	t.Setenv(compose.SandboxKeyEnv, "the-key-of-the-existing-install")
	files, err := stackFiles(context.Background(), sup, compose.ModeDemo, "openneko-demo")
	if err != nil {
		t.Fatal(err)
	}
	if got := materializedNames(files); got != "core.yml,bundled-db.yml,demo.yml,computer.yml,compose.override.yml" || files[len(files)-1] != path {
		t.Fatalf("files = %v; want the operator's own file and no built-in sandbox", files)
	}
	if os.Getenv(compose.SandboxKeyEnv) != "the-key-of-the-existing-install" {
		t.Fatal("the key of the existing install was replaced")
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != handMadeSandboxOverride {
		t.Fatalf("the operator's file changed: %v", err)
	}
	var notice bytes.Buffer
	noteSandboxSkip(&notice, sup)
	if strings.Count(notice.String(), "\n") != 1 || !strings.Contains(notice.String(), "defines the openneko-sandbox service") {
		t.Fatalf("notice = %q, want one line that names the override", notice.String())
	}

	t.Setenv(compose.SandboxKeyEnv, "")
	other := isolateStackDatabase(t)
	writeOperatorOverride(t, handMadeSandboxOverride)
	if got := demoFiles(t, other); strings.Contains(got, "sandbox.yml") {
		t.Fatalf("files = %s", got)
	}
	if os.Getenv(compose.SandboxKeyEnv) != "" {
		t.Fatal("OpenNeko made a key for a sandbox that the operator runs")
	}
}

func TestRemoteSandboxURLSkipsTheBuiltInSandbox(t *testing.T) {
	sup := isolateStackDatabase(t)
	t.Setenv("OPENNEKO_SANDBOX_URL", "https://sandbox.internal:8443")
	if got := demoFiles(t, sup); got != "core.yml,bundled-db.yml,demo.yml,computer.yml" {
		t.Fatalf("files = %s", got)
	}
	if os.Getenv(compose.SandboxKeyEnv) != "" {
		t.Fatal("OpenNeko made a key for a remote sandbox")
	}
	var notice bytes.Buffer
	noteSandboxSkip(&notice, sup)
	if strings.Count(notice.String(), "\n") != 1 || strings.Contains(notice.String(), "sandbox.internal") {
		t.Fatalf("notice = %q, want one line without the URL", notice.String())
	}
}

func TestNoSandboxFlagStaysUntilTheSandboxFlag(t *testing.T) {
	sup := isolateStackDatabase(t)
	if err := applySandboxFlags(true, true); err == nil {
		t.Fatal("--sandbox with --no-sandbox passed")
	}
	if err := applySandboxFlags(false, true); err != nil {
		t.Fatal(err)
	}
	if got := demoFiles(t, sup); got != "core.yml,bundled-db.yml,demo.yml,computer.yml" {
		t.Fatalf("--no-sandbox: files = %s", got)
	}
	if os.Getenv(compose.SandboxKeyEnv) != "" {
		t.Fatal("--no-sandbox made a key")
	}
	t.Setenv(compose.SandboxSwitchEnv, "")
	if err := applySandboxFlags(false, false); err != nil {
		t.Fatal(err)
	}
	if got := demoFiles(t, sup); got != "core.yml,bundled-db.yml,demo.yml,computer.yml" {
		t.Fatalf("a later start with no flag: files = %s", got)
	}
	var notice bytes.Buffer
	noteSandboxSkip(&notice, sup)
	if strings.Count(notice.String(), "\n") != 1 || !strings.Contains(notice.String(), "--sandbox") {
		t.Fatalf("notice = %q, want one line that names --sandbox", notice.String())
	}
	if err := applySandboxFlags(true, false); err != nil {
		t.Fatal(err)
	}
	if got := demoFiles(t, sup); got != "core.yml,bundled-db.yml,demo.yml,sandbox.yml,computer.yml" {
		t.Fatalf("--sandbox: files = %s", got)
	}
	t.Setenv(compose.SandboxSwitchEnv, "")
	if got := demoFiles(t, sup); got != "core.yml,bundled-db.yml,demo.yml,sandbox.yml,computer.yml" {
		t.Fatalf("after --sandbox: files = %s", got)
	}
}

func TestStartAndUpgradeTakeTheSandboxFlags(t *testing.T) {
	start, upgrade := newStartCmd(), newUpgradeCmd()
	for _, flag := range []string{"sandbox", "no-sandbox"} {
		if start.Flags().Lookup(flag) == nil || upgrade.Flags().Lookup(flag) == nil {
			t.Errorf("start or upgrade lacks --%s", flag)
		}
	}
}
