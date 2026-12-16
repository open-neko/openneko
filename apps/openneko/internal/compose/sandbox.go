package compose

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/open-neko/neko/apps/openneko/internal/config"
)

const (
	// SandboxSwitchEnv turns the built-in sandbox off or on; the choice is saved.
	SandboxSwitchEnv   = "OPENNEKO_SANDBOX"
	SandboxOverlayName = "sandbox.yml"
	SandboxKeyEnv      = "OPENNEKO_SANDBOX_KEY"
	sandboxService     = "openneko-sandbox"
	sandboxURLEnv      = "OPENNEKO_SANDBOX_URL"
	sandboxOffMarker   = ".sandbox-off"
)

// SandboxOverlay returns the built-in sandbox overlay. When the install does
// not use it, ok is false and reason says why in one line.
func (s *Supervisor) SandboxOverlay() (overlay Overlay, ok bool, reason string, err error) {
	off, err := s.switchedOff(SandboxSwitchEnv, sandboxOffMarker)
	if err != nil {
		return Overlay{}, false, "", err
	}
	if off {
		return Overlay{}, false, "the operator turned it off; --sandbox or " + SandboxSwitchEnv + "=on turns it on", nil
	}
	if strings.TrimSpace(os.Getenv(sandboxURLEnv)) != "" {
		return Overlay{}, false, sandboxURLEnv + " names another sandbox", nil
	}
	path := filepath.Join(config.Dir(""), "compose.override.yml")
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Overlay{}, false, "", err
	}
	if err == nil {
		own, err := overrideHasSandbox(raw)
		if err != nil {
			return Overlay{}, false, "", fmt.Errorf("%s: %w", path, err)
		}
		if own != "" {
			return Overlay{}, false, path + " " + own, nil
		}
	}
	data, err := fs.ReadFile(s.AssetsFS, "compose/"+SandboxOverlayName)
	if err != nil {
		return Overlay{}, false, "", fmt.Errorf("compose: missing embedded asset compose/%s: %w", SandboxOverlayName, err)
	}
	return Overlay{Name: SandboxOverlayName, Data: data}, true, "", nil
}

// switchedOff saves a choice from the environment and reads the saved one.
func (s *Supervisor) switchedOff(env, markerName string) (bool, error) {
	rt, err := s.runtimeDir()
	if err != nil {
		return false, err
	}
	marker := filepath.Join(rt, markerName)
	switch value := strings.ToLower(strings.TrimSpace(os.Getenv(env))); value {
	case "off":
		if err := os.MkdirAll(rt, 0o755); err != nil {
			return false, err
		}
		return true, os.WriteFile(marker, []byte("off\n"), 0o644)
	case "on":
		if err := os.Remove(marker); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
		return false, nil
	case "":
	default:
		return false, fmt.Errorf("%s must be on or off (got %q)", env, value)
	}
	if _, err := os.Stat(marker); err == nil {
		return true, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	return false, nil
}

// overrideHasSandbox says how an operator's override runs its own sandbox.
// A commented line does not count.
func overrideHasSandbox(raw []byte) (string, error) {
	var doc struct {
		Services map[string]yaml.Node `yaml:"services"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return "", err
	}
	if _, ok := doc.Services[sandboxService]; ok {
		return "defines the " + sandboxService + " service", nil
	}
	for _, line := range strings.Split(string(raw), "\n") {
		code, _, _ := strings.Cut(line, "#")
		if strings.Contains(code, sandboxURLEnv) {
			return "sets " + sandboxURLEnv, nil
		}
	}
	return "", nil
}

// SandboxKey returns the key of the built-in sandbox: the environment's, else
// the saved one, else a new random key that it saves.
func (s *Supervisor) SandboxKey() (string, error) {
	return s.serviceKey(SandboxKeyEnv, "sandbox")
}

func (s *Supervisor) serviceKey(env, label string) (string, error) {
	if value := os.Getenv(env); value != "" {
		return value, nil
	}
	rt, err := s.runtimeDir()
	if err != nil {
		return "", err
	}
	path := filepath.Join(rt, optionalSecretsFile)
	saved := readOptionalSecrets(path)
	if saved[env] != "" {
		return saved[env], nil
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	saved[env] = hex.EncodeToString(raw)
	if err := writeOptionalSecrets(path, saved); err != nil {
		return "", fmt.Errorf("save the %s key: %w", label, err)
	}
	return saved[env], nil
}
