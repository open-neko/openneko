package compose

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const ownSandboxOverride = `services:
  openneko-sandbox:
    image: ghcr.io/open-neko/neko-sandbox:v6.0.2
  openneko-egress:
    image: ghcr.io/open-neko/neko-sandbox:v6.0.2
`

func sandboxSupervisor(t *testing.T) *Supervisor {
	t.Helper()
	isolateConfig(t)
	for _, name := range []string{SandboxSwitchEnv, SandboxKeyEnv, sandboxURLEnv} {
		t.Setenv(name, "")
	}
	assets := sampleFS()
	assets["compose/sandbox.yml"] = sampleFS()["compose/core.yml"]
	return &Supervisor{AssetsFS: assets, RuntimeDir: t.TempDir()}
}

func sandboxInUse(t *testing.T, s *Supervisor) (bool, string) {
	t.Helper()
	overlay, ok, reason, err := s.SandboxOverlay()
	if err != nil {
		t.Fatal(err)
	}
	if ok != (overlay.Name == SandboxOverlayName && len(overlay.Data) > 0) || ok != (reason == "") {
		t.Fatalf("overlay %q, ok %v, reason %q do not agree", overlay.Name, ok, reason)
	}
	return ok, reason
}

func TestSandboxOverlayIsOnByDefault(t *testing.T) {
	s := sandboxSupervisor(t)
	if ok, reason := sandboxInUse(t, s); !ok {
		t.Fatalf("a new install does not use the built-in sandbox: %s", reason)
	}
	if entries, _ := os.ReadDir(s.RuntimeDir); len(entries) != 0 {
		t.Fatalf("the default wrote files: %v", entries)
	}
}

func TestSandboxSwitchOffStaysOffUntilTheOperatorTurnsItOn(t *testing.T) {
	s := sandboxSupervisor(t)
	t.Setenv(SandboxSwitchEnv, "off")
	if ok, reason := sandboxInUse(t, s); ok || !strings.Contains(reason, SandboxSwitchEnv+"=on") {
		t.Fatalf("off: in use %v, reason %q", ok, reason)
	}
	t.Setenv(SandboxSwitchEnv, "")
	if ok, _ := sandboxInUse(t, s); ok {
		t.Fatal("a later run with no switch turned the sandbox on again")
	}
	other := &Supervisor{AssetsFS: s.AssetsFS, RuntimeDir: s.RuntimeDir}
	if ok, _ := sandboxInUse(t, other); ok {
		t.Fatal("another command of the same install does not read the saved choice")
	}
	t.Setenv(SandboxSwitchEnv, "ON")
	if ok, _ := sandboxInUse(t, s); !ok {
		t.Fatal("on did not turn the sandbox on")
	}
	t.Setenv(SandboxSwitchEnv, "")
	if ok, _ := sandboxInUse(t, s); !ok {
		t.Fatal("the sandbox did not stay on")
	}
}

func TestSandboxSwitchRefusesAnotherValue(t *testing.T) {
	s := sandboxSupervisor(t)
	t.Setenv(SandboxSwitchEnv, "maybe")
	if _, _, _, err := s.SandboxOverlay(); err == nil || !strings.Contains(err.Error(), "on or off") {
		t.Fatalf("err = %v", err)
	}
}

func TestSandboxURLInTheEnvironmentSkipsTheOverlay(t *testing.T) {
	s := sandboxSupervisor(t)
	t.Setenv(sandboxURLEnv, "https://user:secret@sandbox.internal:8443")
	ok, reason := sandboxInUse(t, s)
	if ok || !strings.Contains(reason, sandboxURLEnv) || strings.Contains(reason, "sandbox.internal") {
		t.Fatalf("in use %v, reason %q; want a skip that does not print the URL", ok, reason)
	}
	t.Setenv(SandboxSwitchEnv, "on")
	if ok, _ := sandboxInUse(t, s); ok {
		t.Fatal("on must not add a second sandbox beside the remote one")
	}
}

func TestOverrideWithItsOwnSandboxIsLeftAlone(t *testing.T) {
	for name, tc := range map[string]struct {
		body   string
		reason string
	}{
		"service":         {ownSandboxOverride, "defines the openneko-sandbox service"},
		"url by anchor":   {oldOverride, "sets OPENNEKO_SANDBOX_URL"},
		"url in the list": {"services:\n  web:\n    environment:\n      - OPENNEKO_SANDBOX_URL=https://sandbox.internal\n", "sets OPENNEKO_SANDBOX_URL"},
	} {
		t.Run(name, func(t *testing.T) {
			s := sandboxSupervisor(t)
			path := writeOverride(t, tc.body)
			ok, reason := sandboxInUse(t, s)
			if ok || !strings.Contains(reason, tc.reason) || !strings.Contains(reason, path) {
				t.Fatalf("in use %v, reason %q", ok, reason)
			}
			if raw, err := os.ReadFile(path); err != nil || string(raw) != tc.body {
				t.Fatalf("the operator's file changed: %v\n%s", err, raw)
			}
			if _, err := os.Stat(filepath.Join(s.RuntimeDir, optionalSecretsFile)); err == nil {
				t.Fatal("OpenNeko saved a key for a sandbox that the operator runs")
			}
		})
	}
}

func TestOverrideWithoutASandboxKeepsTheBuiltInOne(t *testing.T) {
	s := sandboxSupervisor(t)
	writeOverride(t, "# OPENNEKO_SANDBOX_URL: unix:///old\nservices:\n  web:\n    mem_limit: 1g # no OPENNEKO_SANDBOX_URL here\n")
	if ok, reason := sandboxInUse(t, s); !ok {
		t.Fatalf("a comment turned the sandbox off: %s", reason)
	}
	overlay, _, _, _ := s.SandboxOverlay()
	files, err := s.MaterializeStack(ModeProd, false, overlay)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, file := range files {
		names = append(names, filepath.Base(file))
	}
	if got := strings.Join(names, ","); got != "core.yml,sandbox.yml,compose.override.yml" {
		t.Fatalf("files = %s; the operator's override must come last", got)
	}
}

func TestOverrideThatDoesNotParseStopsTheStart(t *testing.T) {
	s := sandboxSupervisor(t)
	path := writeOverride(t, "services: [\n")
	if _, _, _, err := s.SandboxOverlay(); err == nil || !strings.Contains(err.Error(), path) {
		t.Fatalf("err = %v, want the path of the override", err)
	}
}

func TestSandboxKeyIsRandomAndSavedOnce(t *testing.T) {
	s := sandboxSupervisor(t)
	if err := writeOptionalSecrets(filepath.Join(s.RuntimeDir, optionalSecretsFile), map[string]string{"NEKO_EMBEDDING_API_KEY": "embedding-key"}); err != nil {
		t.Fatal(err)
	}
	key, err := s.SandboxKey()
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := hex.DecodeString(key); err != nil || len(raw) < 32 {
		t.Fatalf("the key is not 32 random bytes in hex: %d characters, %v", len(key), err)
	}
	saved, err := os.ReadFile(filepath.Join(s.RuntimeDir, optionalSecretsFile))
	if err != nil || strings.Contains(string(saved), key) {
		t.Fatalf("the saved file holds the key in plain text, or is missing: %v", err)
	}
	if info, err := os.Stat(filepath.Join(s.RuntimeDir, optionalSecretsFile)); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Fatalf("the saved file is not private: %v", err)
	}
	again, err := (&Supervisor{AssetsFS: s.AssetsFS, RuntimeDir: s.RuntimeDir}).SandboxKey()
	if err != nil || again != key {
		t.Fatalf("a later run got another key: %v", err)
	}
	env := s.composeEnv([]string{"PATH=/bin"})
	if !slices.Contains(env, SandboxKeyEnv+"="+key) || !slices.Contains(env, "NEKO_EMBEDDING_API_KEY=embedding-key") {
		t.Fatal("compose does not get the saved sandbox key and the saved embedding key")
	}
	other := sandboxSupervisor(t)
	if second, err := other.SandboxKey(); err != nil || second == key {
		t.Fatalf("two installs share one key: %v", err)
	}
}

func TestSandboxKeyOfTheOperatorWins(t *testing.T) {
	s := sandboxSupervisor(t)
	t.Setenv(SandboxKeyEnv, "the-operator-set-this-sandbox-key")
	key, err := s.SandboxKey()
	if err != nil || key != "the-operator-set-this-sandbox-key" {
		t.Fatalf("key replaced: %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.RuntimeDir, optionalSecretsFile)); err == nil {
		t.Fatal("SandboxKey wrote a file for a key from the environment")
	}
	s.composeEnv(os.Environ())
	t.Setenv(SandboxKeyEnv, "")
	if key, err := s.SandboxKey(); err != nil || key != "the-operator-set-this-sandbox-key" {
		t.Fatalf("the saved operator key was replaced: %v", err)
	}
}
