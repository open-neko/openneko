package cli

import (
	"bytes"
	"encoding/hex"
	"os"
	"strings"
	"testing"

	"github.com/open-neko/neko/apps/openneko/assets"
	"github.com/open-neko/neko/apps/openneko/internal/compose"
)

func TestStackStartsTheComputerServiceWithAKeyItMakes(t *testing.T) {
	sup := isolateStackDatabase(t)
	if got := demoFiles(t, sup); !strings.HasSuffix(got, ",computer.yml") {
		t.Fatalf("files = %s", got)
	}
	key := os.Getenv(compose.ComputerKeyEnv)
	if raw, err := hex.DecodeString(key); err != nil || len(raw) < 32 {
		t.Fatalf("the key is not 32 random bytes in hex: %d characters", len(key))
	}
	if key == os.Getenv(compose.SandboxKeyEnv) {
		t.Fatal("the computer service and the sandbox share one key")
	}
	os.Unsetenv(compose.ComputerKeyEnv)
	demoFiles(t, sup)
	if os.Getenv(compose.ComputerKeyEnv) != key {
		t.Fatal("a later start made another key")
	}
}

func TestNoComputerFlagStaysUntilTheComputerFlag(t *testing.T) {
	sup := isolateStackDatabase(t)
	if err := applyComputerFlags(true, true); err == nil {
		t.Fatal("--computer with --no-computer passed")
	}
	if err := applyComputerFlags(false, true); err != nil {
		t.Fatal(err)
	}
	if got := demoFiles(t, sup); strings.Contains(got, "computer.yml") || os.Getenv(compose.ComputerKeyEnv) != "" {
		t.Fatalf("--no-computer: files = %s", got)
	}
	t.Setenv(compose.ComputerSwitchEnv, "")
	if got := demoFiles(t, sup); strings.Contains(got, "computer.yml") {
		t.Fatalf("a later start with no flag: files = %s", got)
	}
	var notice bytes.Buffer
	noteSandboxSkip(&notice, sup)
	if strings.Count(notice.String(), "\n") != 1 || !strings.Contains(notice.String(), "--computer") {
		t.Fatalf("notice = %q", notice.String())
	}
	if err := applyComputerFlags(true, false); err != nil {
		t.Fatal(err)
	}
	if got := demoFiles(t, sup); !strings.Contains(got, "computer.yml") {
		t.Fatalf("--computer: files = %s", got)
	}
}

func TestAnotherComputerServiceSkipsTheBuiltInOne(t *testing.T) {
	sup := isolateStackDatabase(t)
	t.Setenv("OPENNEKO_COMPUTER_URL", "http://computer.internal:8092")
	if got := demoFiles(t, sup); strings.Contains(got, "computer.yml") {
		t.Fatalf("files = %s", got)
	}
	t.Setenv("OPENNEKO_COMPUTER_URL", "")
	writeOperatorOverride(t, "services:\n  openneko-computer:\n    image: my-computer\n")
	if got := demoFiles(t, sup); strings.Contains(got, "computer.yml") {
		t.Fatalf("an override with its own service: files = %s", got)
	}
}

func TestComputerOverlayGivesWebTheServiceAndItsKey(t *testing.T) {
	raw, err := assets.ComposeFS.ReadFile("compose/" + compose.ComputerOverlayName)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"ghcr.io/open-neko/neko-computer:${OPENNEKO_VERSION",
		"ghcr.io/open-neko/neko-computer-desktop:${OPENNEKO_VERSION:-latest}",
		"OPENNEKO_COMPUTER_URL: http://openneko-computer:8092",
		"OPENNEKO_COMPUTER_KEY_FILE: /run/secrets/computer-key",
		"environment: OPENNEKO_COMPUTER_KEY",
		"/var/run/docker.sock:/var/run/docker.sock",
	} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("the overlay lacks %q", want)
		}
	}
	if strings.Contains(string(raw), "ports:") {
		t.Error("the computer service has a port on the host")
	}
}
