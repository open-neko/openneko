// Package compose is a thin wrapper around `docker compose`. It materializes
// the embedded compose files under OPENNEKO_WORKSPACE_ROOT when set, otherwise
// under the current directory, picks the right overlay per mode, and forwards
// I/O + signals to the child.
package compose

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"github.com/open-neko/neko/apps/openneko/internal/config"
	"github.com/open-neko/neko/apps/openneko/internal/installation"
	"github.com/open-neko/neko/apps/openneko/internal/instance"
)

type Mode string

const (
	ModeProd Mode = "prod"
	ModeDev  Mode = "dev"
	ModeDemo Mode = "demo"
)

const (
	projectNameMarker    = ".project-name"
	imageVersionMarker   = ".image-version"
	installationIDMarker = ".installation-id"
)

// Supervisor is the host-side controller; assets are the embedded files the
// supervisor materializes before running compose.
type Supervisor struct {
	// AssetsFS holds the embedded compose files. Layout:
	//   compose/core.yml
	//   compose/dev.yml
	//   compose/demo.yml
	//   compose/bundled-db.yml
	//   compose/sandbox.yml
	AssetsFS fs.FS
	// RuntimeDir is where compose files are written. Defaults to
	// $OPENNEKO_WORKSPACE_ROOT/.openneko/runtime/ when that variable is set,
	// otherwise <cwd>/.openneko/runtime/.
	RuntimeDir string
	// GOOS lets tests stub the platform.
	GOOS string
	// Notice receives the warning about ignored override entries; nil is stderr.
	Notice          io.Writer
	overrideNoticed bool
}

func New(assets fs.FS) *Supervisor {
	return &Supervisor{
		AssetsFS: assets,
		GOOS:     runtime.GOOS,
	}
}

func (s *Supervisor) runtimeDir() (string, error) {
	if s.RuntimeDir != "" {
		return s.RuntimeDir, nil
	}
	if workspaceRoot := strings.TrimSpace(os.Getenv("OPENNEKO_WORKSPACE_ROOT")); workspaceRoot != "" {
		root, err := filepath.Abs(workspaceRoot)
		if err != nil {
			return "", err
		}
		if name := instance.Current(); name != "" {
			return filepath.Join(root, ".openneko", "instances", name, "runtime"), nil
		}
		return filepath.Join(root, ".openneko", "runtime"), nil
	}
	if stateDir, ok, err := instance.StateDir(); err != nil {
		return "", err
	} else if ok {
		return filepath.Join(stateDir, "runtime"), nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	here := filepath.Join(cwd, ".openneko", "runtime")
	if _, err := os.Stat(here); err == nil {
		return here, nil
	}
	// The unnamed install keeps its runtime where it first started. A
	// command from another folder uses the install in the home folder.
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		atHome := filepath.Join(home, ".openneko", "runtime")
		if _, err := os.Stat(filepath.Join(atHome, projectNameMarker)); err == nil {
			return atHome, nil
		}
	}
	return here, nil
}

// Materialize writes the embedded compose files for the given mode into the
// runtime dir and returns the list of `-f` paths to pass to `docker compose`.
// Dev and demo modes get the bundled database; prod mode does not.
func (s *Supervisor) Materialize(mode Mode) ([]string, error) {
	return s.MaterializeStack(mode, mode == ModeDev || mode == ModeDemo)
}

// MaterializeStack is Materialize with an explicit choice of the bundled
// database. A prod install takes it only as a legacy install.
// Overlay is a compose file that the CLI writes at start, after the
// embedded files and before the operator's compose.override.yml.
type Overlay struct {
	Name string
	Data []byte
}

func (s *Supervisor) MaterializeStack(mode Mode, bundledDB bool, overlays ...Overlay) ([]string, error) {
	rt, err := s.runtimeDir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(rt, 0o755); err != nil {
		return nil, err
	}
	files := []string{"compose/core.yml"}
	// The bundled database goes before the mode file: Compose 2.40 drops its
	// !reset of the URL secret when demo.yml sits between it and core.yml.
	if bundledDB {
		files = append(files, "compose/bundled-db.yml")
	}
	switch mode {
	case ModeDev:
		files = append(files, "compose/dev.yml")
	case ModeDemo:
		files = append(files, "compose/demo.yml")
	case ModeProd, "":
		// core only
	default:
		return nil, fmt.Errorf("compose: unknown mode %q (want prod|dev|demo)", mode)
	}
	var out []string
	for _, name := range files {
		raw, err := fs.ReadFile(s.AssetsFS, name)
		if err != nil {
			return nil, fmt.Errorf("compose: missing embedded asset %s: %w", name, err)
		}
		dst := filepath.Join(rt, filepath.Base(name))
		if err := os.WriteFile(dst, raw, 0o644); err != nil {
			return nil, err
		}
		out = append(out, dst)
	}
	for _, overlay := range overlays {
		dst := filepath.Join(rt, overlay.Name)
		if err := os.WriteFile(dst, overlay.Data, 0o644); err != nil {
			return nil, err
		}
		out = append(out, dst)
	}
	override, err := s.overrideFile(rt)
	if err != nil {
		return nil, err
	}
	if override != "" {
		out = append(out, override)
	}
	return out, nil
}

// ProjectName returns the compose project name to use for the current
// invocation. On `start`, callers should pass the mode so containers/
// volumes/networks land as openneko-<mode>-*. start persists the chosen
// project name to .openneko/runtime/.project-name so stop/logs/status
// pick the same project up without needing --mode every time. A named install
// safely derives its own project when the marker is absent; the unnamed legacy
// install falls back to "openneko".
func (s *Supervisor) ProjectName(modeIfStarting Mode) (string, error) {
	rt, err := s.runtimeDir()
	if err != nil {
		return "", err
	}
	marker := filepath.Join(rt, projectNameMarker)
	if modeIfStarting != "" {
		name := ProjectNameForMode(modeIfStarting)
		_ = os.MkdirAll(rt, 0o755)
		_ = os.WriteFile(marker, []byte(name+"\n"), 0o644)
		return name, nil
	}
	if b, err := os.ReadFile(marker); err == nil {
		v := strings.TrimSpace(string(b))
		if v != "" {
			return v, nil
		}
	}
	if name := instance.Current(); name != "" {
		settings, ok, err := installation.Load(config.Dir(""))
		if err != nil {
			return "", err
		}
		if ok {
			return ProjectNameForModeAndInstance(Mode(settings.Mode), name), nil
		}
		// A named command must never fall through to the legacy "openneko"
		// project: even an incomplete setup should remain inside its namespace.
		return ProjectNameForModeAndInstance(ModeProd, name), nil
	}
	return "openneko", nil
}

// InstallationID returns a random identity tied to this runtime directory.
// It separates two OpenNeko stacks that use the same mode/project name from
// different working directories. Reinstalling in the same directory reuses
// it; `openneko backup` keys and default backup directories are scoped by it.
func (s *Supervisor) InstallationID() (string, error) {
	if value, err := s.SavedInstallationID(); err != nil || value != "" {
		return value, err
	}
	rt, err := s.runtimeDir()
	if err != nil {
		return "", err
	}
	marker := filepath.Join(rt, installationIDMarker)
	if err := os.MkdirAll(rt, 0o755); err != nil {
		return "", err
	}
	value, err := generateInstallationID()
	if err != nil {
		return "", err
	}
	file, err := os.OpenFile(marker, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return s.InstallationID()
	}
	if err != nil {
		return "", err
	}
	if _, err := file.WriteString(value + "\n"); err != nil {
		_ = file.Close()
		_ = os.Remove(marker)
		return "", err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(marker)
		return "", err
	}
	return value, nil
}

// SavedInstallationID returns the identity that InstallationID made, or ""
// when it made none yet. It writes nothing.
func (s *Supervisor) SavedInstallationID() (string, error) {
	rt, err := s.runtimeDir()
	if err != nil {
		return "", err
	}
	marker := filepath.Join(rt, installationIDMarker)
	raw, err := os.ReadFile(marker)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	value := strings.TrimSpace(string(raw))
	if decoded, err := hex.DecodeString(value); err != nil || len(decoded) != 16 {
		return "", fmt.Errorf("compose: invalid installation identity %s", marker)
	}
	return value, nil
}

func generateInstallationID() (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

// ProjectNameForMode is the canonical compose project name for a stack mode.
func ProjectNameForMode(mode Mode) string {
	return ProjectNameForModeAndInstance(mode, instance.Current())
}

// ProjectNameForModeAndInstance returns the stable Compose project name. The
// empty instance retains the pre-multi-instance project names exactly.
func ProjectNameForModeAndInstance(mode Mode, name string) string {
	if mode == "" {
		mode = ModeProd
	}
	if name != "" {
		return "openneko-" + name + "-" + string(mode)
	}
	return "openneko-" + string(mode)
}

// ModeFromProjectName recovers the stack mode from a project marker written by
// ProjectName. The bool is false for legacy names or unrelated projects.
func ModeFromProjectName(project string) (Mode, bool) {
	mode, _, ok := IdentityFromProjectName(project)
	return mode, ok
}

// IdentityFromProjectName parses both legacy openneko-<mode> projects and
// named openneko-<instance>-<mode> projects.
func IdentityFromProjectName(project string) (Mode, string, bool) {
	const prefix = "openneko-"
	if !strings.HasPrefix(project, prefix) {
		return "", "", false
	}
	rest := strings.TrimPrefix(project, prefix)
	for _, mode := range []Mode{ModeProd, ModeDev, ModeDemo} {
		if rest == string(mode) {
			return mode, "", true
		}
		suffix := "-" + string(mode)
		if strings.HasSuffix(rest, suffix) {
			name := strings.TrimSuffix(rest, suffix)
			if instance.Validate(name) == nil && name != "" {
				return mode, name, true
			}
		}
	}
	return "", "", false
}

// ImageVersion reads the persisted image tag for this install. An empty string
// means callers should use their normal default.
func (s *Supervisor) ImageVersion() (string, error) {
	rt, err := s.runtimeDir()
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(filepath.Join(rt, imageVersionMarker))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

// WriteImageVersion persists the image tag subsequent starts should use.
func (s *Supervisor) WriteImageVersion(version string) error {
	rt, err := s.runtimeDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(rt, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(rt, imageVersionMarker), []byte(strings.TrimSpace(version)+"\n"), 0o644)
}

// optionalSecrets feed compose secrets that may be empty. Compose refuses
// to start a service whose secret variable is unset.
var optionalSecrets = []string{"OPENNEKO_SANDBOX_KEY", "OPENNEKO_COMPUTER_KEY", "NEKO_EMBEDDING_API_KEY"}

// ComposeEnv sets each optional secret variable that env lacks to empty.
func ComposeEnv(env []string) []string {
	out := slices.Clip(env)
	for _, name := range optionalSecrets {
		if !slices.ContainsFunc(env, func(kv string) bool { return strings.HasPrefix(kv, name+"=") }) {
			out = append(out, name+"=")
		}
	}
	return out
}

const optionalSecretsFile = ".optional-secrets.json"

// composeEnv keeps the optional secrets between runs. A value in env is saved,
// encrypted, in the runtime folder; an empty value removes the saved one; an
// unset variable takes the saved value.
func (s *Supervisor) composeEnv(env []string) []string {
	dir, err := s.runtimeDir()
	if err != nil {
		return ComposeEnv(env)
	}
	path := filepath.Join(dir, optionalSecretsFile)
	saved := readOptionalSecrets(path)
	out := slices.Clip(env)
	changed := false
	for _, name := range optionalSecrets {
		value, set := envValue(env, name)
		switch {
		case set && value != "":
			if saved[name] != value {
				saved[name] = value
				changed = true
			}
		case set:
			if _, ok := saved[name]; ok {
				delete(saved, name)
				changed = true
			}
		case saved[name] != "":
			out = append(out, name+"="+saved[name])
		}
	}
	if changed {
		if err := writeOptionalSecrets(path, saved); err != nil && s.Notice != nil {
			fmt.Fprintf(s.Notice, "warning: could not save %s: %v\n", path, err)
		}
	}
	return ComposeEnv(out)
}

func envValue(env []string, name string) (string, bool) {
	for i := len(env) - 1; i >= 0; i-- {
		if value, ok := strings.CutPrefix(env[i], name+"="); ok {
			return value, true
		}
	}
	return "", false
}

func readOptionalSecrets(path string) map[string]string {
	out := map[string]string{}
	raw, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	var stored map[string]string
	if json.Unmarshal(raw, &stored) != nil {
		return out
	}
	for name, value := range stored {
		if plain, err := config.MaybeDecryptValue("", value); err == nil && plain != "" {
			out[name] = plain
		}
	}
	return out
}

func writeOptionalSecrets(path string, values map[string]string) error {
	stored := map[string]string{}
	for name, value := range values {
		enc, err := config.EncryptValue("", value)
		if err != nil {
			return err
		}
		stored[name] = enc
	}
	raw, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Run shells out to `docker compose -p <project> -f <files…> <args…>`,
// forwarding I/O and signals. Returns the child's exit code. Pass
// projectName as the empty string to let docker compose default to the
// runtime dir name (not recommended).
func (s *Supervisor) Run(ctx context.Context, projectName string, files, args []string, stdout, stderr *os.File) (int, error) {
	return s.RunIO(ctx, projectName, files, args, os.Stdin, stdout, stderr)
}

// RunIO is Run with caller-supplied streams, so a command such as
// `exec -T neko-db pg_dump` can be streamed into or out of the CLI.
func (s *Supervisor) RunIO(ctx context.Context, projectName string, files, args []string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	dockerArgs := []string{"compose"}
	if projectName != "" {
		dockerArgs = append(dockerArgs, "-p", projectName)
	}
	for _, f := range files {
		dockerArgs = append(dockerArgs, "-f", f)
	}
	dockerArgs = append(dockerArgs, args...)
	cmd := exec.CommandContext(ctx, "docker", dockerArgs...)
	cmd.Env = s.composeEnv(os.Environ())
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.Stdin = stdin
	if err := cmd.Start(); err != nil {
		return 1, err
	}
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigs)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	for {
		select {
		case sig := <-sigs:
			if cmd.Process != nil {
				_ = cmd.Process.Signal(sig)
			}
		case err := <-done:
			if err != nil {
				var exitErr *exec.ExitError
				if errors.As(err, &exitErr) {
					return exitErr.ExitCode(), nil
				}
				return 1, err
			}
			return 0, nil
		}
	}
}

// VolumeExists reports whether Docker has a volume with this name.
func (s *Supervisor) VolumeExists(ctx context.Context, name string) (bool, error) {
	var stderr strings.Builder
	cmd := exec.CommandContext(ctx, "docker", "volume", "ls", "-q", "--filter", "name=^"+regexp.QuoteMeta(name)+"$")
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return false, fmt.Errorf("docker volume ls: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.TrimSpace(line) == name {
			return true, nil
		}
	}
	return false, nil
}

// EnsureImage pulls image unless it's already present locally. Used to warm the
// agent sandbox image at install time so the gateway's first sandbox-create
// (i.e. the user's first chat) doesn't block on a multi-hundred-MB pull.
func (s *Supervisor) EnsureImage(ctx context.Context, image string, stdout, stderr *os.File) error {
	if exec.CommandContext(ctx, "docker", "image", "inspect", image).Run() == nil {
		return nil // already local
	}
	return s.PullImage(ctx, image, stdout, stderr)
}

// PullImage always asks Docker for the image ref, even if a local tag exists.
func (s *Supervisor) PullImage(ctx context.Context, image string, stdout, stderr *os.File) error {
	cmd := exec.CommandContext(ctx, "docker", "pull", image)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	return cmd.Run()
}
