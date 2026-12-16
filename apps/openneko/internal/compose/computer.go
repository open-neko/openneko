package compose

import (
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
	// ComputerSwitchEnv turns the built-in computer service off or on; the choice is saved.
	ComputerSwitchEnv   = "OPENNEKO_COMPUTER"
	ComputerOverlayName = "computer.yml"
	ComputerKeyEnv      = "OPENNEKO_COMPUTER_KEY"
	computerService     = "openneko-computer"
	computerURLEnv      = "OPENNEKO_COMPUTER_URL"
	computerOffMarker   = ".computer-off"
)

// ComputerOverlay returns the built-in computer overlay. When the install
// does not use it, ok is false and reason says why in one line.
func (s *Supervisor) ComputerOverlay() (overlay Overlay, ok bool, reason string, err error) {
	off, err := s.switchedOff(ComputerSwitchEnv, computerOffMarker)
	if err != nil {
		return Overlay{}, false, "", err
	}
	if off {
		return Overlay{}, false, "the operator turned it off; --computer or " + ComputerSwitchEnv + "=on turns it on", nil
	}
	if strings.TrimSpace(os.Getenv(computerURLEnv)) != "" {
		return Overlay{}, false, computerURLEnv + " names another computer service", nil
	}
	path := filepath.Join(config.Dir(""), "compose.override.yml")
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Overlay{}, false, "", err
	}
	if err == nil {
		var doc struct {
			Services map[string]yaml.Node `yaml:"services"`
		}
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			return Overlay{}, false, "", fmt.Errorf("%s: %w", path, err)
		}
		if _, own := doc.Services[computerService]; own {
			return Overlay{}, false, path + " defines the " + computerService + " service", nil
		}
	}
	data, err := fs.ReadFile(s.AssetsFS, "compose/"+ComputerOverlayName)
	if err != nil {
		return Overlay{}, false, "", fmt.Errorf("compose: missing embedded asset compose/%s: %w", ComputerOverlayName, err)
	}
	return Overlay{Name: ComputerOverlayName, Data: data}, true, "", nil
}

// ComputerKey returns the key of the built-in computer service: the
// environment's, else the saved one, else a new random key that it saves.
func (s *Supervisor) ComputerKey() (string, error) {
	return s.serviceKey(ComputerKeyEnv, "computer")
}
