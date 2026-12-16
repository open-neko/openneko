package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/open-neko/neko/apps/openneko/internal/compose"
	"github.com/open-neko/neko/apps/openneko/internal/config"
	"github.com/open-neko/neko/apps/openneko/internal/version"
)

const bundledDatabaseVolume = "neko-db-data"

var errNoDatabaseURL = errors.New(`prod mode needs OpenNeko's database URL, and none is set.
Give OpenNeko a Postgres database that you run, then do one of these:
  openneko setup --database-url 'postgres://USER:PASSWORD@HOST:5432/DATABASE?sslmode=verify-full'
  set OPENNEKO_DATABASE_URL_FILE to a file that holds the URL
To try OpenNeko with a bundled database, use --mode demo or --mode dev`)

var volumeExists = func(ctx context.Context, sup *compose.Supervisor, name string) (bool, error) {
	return sup.VolumeExists(ctx, name)
}

// composeURL records the URL that stackFiles put into OPENNEKO_DATABASE_URL
// for compose, and the value that the operator had there. The containers'
// form of the URL names files that this host does not have.
var composeURL struct{ container, operator string }

type stackDatabase struct {
	url     string
	bundled bool
}

func resolveStackDatabase(ctx context.Context, sup *compose.Supervisor, mode compose.Mode, project string) (stackDatabase, error) {
	if mode == compose.ModeDev || mode == compose.ModeDemo {
		return stackDatabase{bundled: true}, nil
	}
	local, _ := config.ReadLocal("")
	configured, err := databaseURL(local)
	if err != nil {
		return stackDatabase{}, err
	}
	if configured != "" {
		return stackDatabase{url: configured}, nil
	}
	legacy, err := volumeExists(ctx, sup, project+"_"+bundledDatabaseVolume)
	if err != nil {
		return stackDatabase{}, err
	}
	if legacy {
		return stackDatabase{bundled: true}, nil
	}
	return stackDatabase{}, errNoDatabaseURL
}

// stackFiles materializes the compose files for mode and puts the database
// URL into this process's environment, where compose reads the
// database-url secret.
func stackFiles(ctx context.Context, sup *compose.Supervisor, mode compose.Mode, project string) ([]string, error) {
	if err := pinImageVersion(sup); err != nil {
		return nil, err
	}
	database, err := resolveStackDatabase(ctx, sup, mode, project)
	if err != nil {
		return nil, err
	}
	for _, file := range databaseTLSFiles {
		_ = os.Unsetenv(file.env)
	}
	overlays, err := serviceOverlays(sup)
	if err != nil {
		return nil, err
	}
	if database.bundled {
		_ = os.Unsetenv("OPENNEKO_DATABASE_URL")
		return sup.MaterializeStack(mode, true, overlays...)
	}
	containerURL, contents, err := containerDatabaseURL(database.url)
	if err != nil {
		return nil, err
	}
	if current := os.Getenv(config.DatabaseURLEnv); composeURL.container == "" || current != composeURL.container {
		composeURL.operator = strings.TrimSpace(current)
	}
	composeURL.container = containerURL
	if err := os.Setenv("OPENNEKO_DATABASE_URL", containerURL); err != nil {
		return nil, fmt.Errorf("pass the database URL to compose: %w", err)
	}
	var tls []string
	for _, file := range databaseTLSFiles {
		content, ok := contents[file.secret]
		if !ok {
			continue
		}
		if err := os.Setenv(file.env, content); err != nil {
			return nil, fmt.Errorf("pass %s to compose: %w", file.param, err)
		}
		tls = append(tls, file.secret)
	}
	if len(tls) > 0 {
		overlays = append(overlays, compose.Overlay{Name: "database-tls.yml", Data: databaseTLSOverlay(tls)})
	}
	supplied, err := config.SuppliedRootSecrets("")
	if err != nil {
		return nil, err
	}
	if key := supplied[config.SecretKeyEnv]; key != "" {
		if err := os.Setenv(config.SecretKeyEnv, key); err != nil {
			return nil, fmt.Errorf("pass the secret-key to compose: %w", err)
		}
		values := map[string]string{"database-url": containerURL, "secret-key": key}
		for _, secret := range tls {
			values[secret] = contents[secret]
		}
		files, err := memorySecretFiles(memorySecretRoot, project, values)
		if err != nil {
			return nil, err
		}
		overlays = append(overlays, compose.Overlay{Name: "memory-secrets.yml", Data: memorySecretsOverlay(files)})
	}
	return sup.MaterializeStack(mode, false, overlays...)
}

// memorySecretRoot is a folder that the OS keeps in memory, or "" when the
// OS has none that Docker can mount.
var memorySecretRoot = func() string {
	if runtime.GOOS != "linux" {
		return ""
	}
	if info, err := os.Stat("/dev/shm"); err != nil || !info.IsDir() {
		return ""
	}
	return "/dev/shm"
}()

// memorySecretFiles writes each secret to a file under root and returns the
// paths. With no root it returns nil, and compose reads the variables.
// A container reads its file through a mount, so the file is 0444; the
// folder is 0700, so no other account of the host reaches it.
func memorySecretFiles(root, project string, values map[string]string) (map[string]string, error) {
	if root == "" {
		return nil, nil
	}
	dir := filepath.Join(root, "openneko-"+project)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, err
	}
	files := map[string]string{}
	for name, value := range values {
		path := filepath.Join(dir, name)
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, []byte(value), 0o444); err != nil {
			return nil, err
		}
		if err := os.Chmod(tmp, 0o444); err != nil {
			return nil, err
		}
		if err := os.Rename(tmp, path); err != nil {
			return nil, err
		}
		files[name] = path
	}
	return files, nil
}

// memorySecretsOverlay gives the secret-key to each service that reads the
// config volume, and points each secret in files at its memory file.
func memorySecretsOverlay(files map[string]string) []byte {
	var b strings.Builder
	b.WriteString("# Written by openneko start: the secret-key comes from outside the config volume.\nservices:\n")
	for _, service := range databaseServices {
		if service == "openneko-serve" {
			continue
		}
		fmt.Fprintf(&b, "  %s:\n    secrets:\n      - source: secret-key\n        uid: \"1001\"\n        gid: \"1001\"\n        mode: 0400\n", service)
		b.WriteString("    environment:\n      OPENNEKO_SECRET_KEY_FILE: /run/secrets/secret-key\n")
	}
	b.WriteString("secrets:\n")
	if _, ok := files["secret-key"]; !ok {
		fmt.Fprintf(&b, "  secret-key:\n    environment: %s\n", config.SecretKeyEnv)
	}
	names := slices.Sorted(maps.Keys(files))
	for _, name := range names {
		fmt.Fprintf(&b, "  %s: !override\n    file: %s\n", name, files[name])
	}
	return []byte(b.String())
}

// openneko-serve gets no URL secret, but its role URLs keep the main URL's
// TLS parameters, so it needs the files.
var databaseServices = []string{"database-check", "storage-reconcile", "neko-migrate", "openneko-serve-init", "openneko-serve-keys", "openneko-serve", "web"}

var databaseTLSFiles = []struct{ param, secret, env string }{
	{"sslrootcert", "database-ca", "OPENNEKO_DATABASE_CA"},
	{"sslcert", "database-cert", "OPENNEKO_DATABASE_CERT"},
	{"sslkey", "database-key", "OPENNEKO_DATABASE_KEY"},
}

// containerDatabaseURL reads the TLS files that raw names on this host and
// points raw at the copies that compose puts in /run/secrets.
func containerDatabaseURL(raw string) (string, map[string]string, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return raw, nil, nil
	}
	query := u.Query()
	contents := map[string]string{}
	for _, file := range databaseTLSFiles {
		path := query.Get(file.param)
		if path == "" || (file.param == "sslrootcert" && path == "system") {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return "", nil, fmt.Errorf("the database URL names %s=%s, and openneko cannot read it: %w", file.param, path, err)
		}
		if len(strings.TrimSpace(string(data))) == 0 {
			return "", nil, fmt.Errorf("the database URL names %s=%s, and the file is empty", file.param, path)
		}
		contents[file.secret] = string(data)
		query.Set(file.param, "/run/secrets/"+file.secret)
	}
	if len(contents) == 0 {
		return raw, nil, nil
	}
	u.RawQuery = query.Encode()
	return u.String(), contents, nil
}

func databaseTLSOverlay(secrets []string) []byte {
	var b strings.Builder
	b.WriteString("# Written by openneko start: the TLS files that the database URL names.\nservices:\n")
	for _, service := range databaseServices {
		fmt.Fprintf(&b, "  %s:\n    secrets:\n", service)
		for _, secret := range secrets {
			fmt.Fprintf(&b, "      - source: %s\n        uid: \"1001\"\n        gid: \"1001\"\n        mode: 0400\n", secret)
		}
	}
	b.WriteString("secrets:\n")
	for _, file := range databaseTLSFiles {
		for _, secret := range secrets {
			if secret == file.secret {
				fmt.Fprintf(&b, "  %s:\n    environment: %s\n", file.secret, file.env)
			}
		}
	}
	return []byte(b.String())
}

// ensureSetupDatabaseURL gives a prod install its database URL before the
// first bring-up: from --database-url, else from a prompt.
func ensureSetupDatabaseURL(ctx context.Context, sup *compose.Supervisor, mode compose.Mode, flagURL string, interactive bool, ask func(string) (string, error)) error {
	flagURL = strings.TrimSpace(flagURL)
	if mode != compose.ModeProd {
		if flagURL != "" {
			return fmt.Errorf("--database-url is for prod mode; %s mode runs its own database", mode)
		}
		return nil
	}
	if flagURL == "" {
		project, err := sup.ProjectName(mode)
		if err != nil {
			return err
		}
		_, err = resolveStackDatabase(ctx, sup, mode, project)
		if !errors.Is(err, errNoDatabaseURL) {
			return err
		}
		if !interactive {
			return err
		}
		flagURL, err = ask("OpenNeko's database URL (postgres://USER:PASSWORD@HOST:5432/DATABASE?sslmode=verify-full): ")
		if err != nil {
			return err
		}
		flagURL = strings.TrimSpace(flagURL)
	}
	if err := checkDatabaseURLShape(flagURL); err != nil {
		return err
	}
	return config.WriteLocalDatabaseURL("", flagURL)
}

func checkDatabaseURLShape(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Hostname() == "" {
		return errors.New("the database URL must look like postgres://USER:PASSWORD@HOST:5432/DATABASE")
	}
	switch strings.ToLower(u.Hostname()) {
	case "localhost", "127.0.0.1", "::1":
		return fmt.Errorf("the database host %q is the container itself; give an address that the OpenNeko containers can reach, such as host.docker.internal or the server's name", u.Hostname())
	}
	return nil
}

func usesBundledDatabase(files []string) bool {
	for _, file := range files {
		if filepath.Base(file) == "bundled-db.yml" {
			return true
		}
	}
	return false
}

// pinImageVersion pins compose's image tags for every command that runs the
// stack: OPENNEKO_VERSION when the caller set it, else the tag that
// `openneko upgrade` stored, else this binary's version.
func pinImageVersion(sup *compose.Supervisor) error {
	if os.Getenv("OPENNEKO_VERSION") != "" {
		return nil
	}
	imageVersion, err := sup.ImageVersion()
	if err != nil {
		return err
	}
	if imageVersion == "" {
		imageVersion = "v" + version.Version
	}
	return os.Setenv("OPENNEKO_VERSION", imageVersion)
}

// allStackFiles materializes the services of every mode for a command that
// acts on what the install runs. The sandbox recipe in an override requires
// OPENNEKO_VERSION, so the install's image tag goes in first.
func allStackFiles(sup *compose.Supervisor) ([]string, error) {
	if err := pinImageVersion(sup); err != nil {
		return nil, err
	}
	overlays, err := serviceOverlays(sup)
	if err != nil {
		return nil, err
	}
	return sup.MaterializeStack(compose.ModeDemo, true, overlays...)
}

// sandboxOverlays returns the built-in sandbox overlay, when the install uses
// it, and puts its key into this process's environment for compose.
func sandboxOverlays(sup *compose.Supervisor) ([]compose.Overlay, error) {
	overlay, ok, _, err := sup.SandboxOverlay()
	if err != nil || !ok {
		return nil, err
	}
	key, err := sup.SandboxKey()
	if err != nil {
		return nil, err
	}
	if err := os.Setenv(compose.SandboxKeyEnv, key); err != nil {
		return nil, err
	}
	return []compose.Overlay{overlay}, nil
}

// serviceOverlays returns the overlays of the built-in sandbox and the
// built-in computer service, for each one that the install uses.
func serviceOverlays(sup *compose.Supervisor) ([]compose.Overlay, error) {
	overlays, err := sandboxOverlays(sup)
	if err != nil {
		return nil, err
	}
	overlay, ok, _, err := sup.ComputerOverlay()
	if err != nil || !ok {
		return overlays, err
	}
	key, err := sup.ComputerKey()
	if err != nil {
		return nil, err
	}
	if err := os.Setenv(compose.ComputerKeyEnv, key); err != nil {
		return nil, err
	}
	return append(overlays, overlay), nil
}

// applyComputerFlags turns --computer and --no-computer into the saved switch.
func applyComputerFlags(on, off bool) error {
	switch {
	case on && off:
		return errors.New("--computer and --no-computer are mutually exclusive")
	case off:
		return os.Setenv(compose.ComputerSwitchEnv, "off")
	case on:
		return os.Setenv(compose.ComputerSwitchEnv, "on")
	}
	return nil
}

// applySandboxFlags turns --sandbox and --no-sandbox into the saved switch.
func applySandboxFlags(on, off bool) error {
	switch {
	case on && off:
		return errors.New("--sandbox and --no-sandbox are mutually exclusive")
	case off:
		return os.Setenv(compose.SandboxSwitchEnv, "off")
	case on:
		return os.Setenv(compose.SandboxSwitchEnv, "on")
	}
	return nil
}

// noteSandboxSkip prints one line when the install does not use the built-in sandbox.
func noteSandboxSkip(out io.Writer, sup *compose.Supervisor) {
	if _, ok, reason, err := sup.SandboxOverlay(); err == nil && !ok {
		fmt.Fprintf(out, "sandbox: OpenNeko does not start the built-in sandbox: %s.\n", reason)
	}
	if _, ok, reason, err := sup.ComputerOverlay(); err == nil && !ok {
		fmt.Fprintf(out, "computer: OpenNeko does not start the built-in computer service: %s.\n", reason)
	}
}
