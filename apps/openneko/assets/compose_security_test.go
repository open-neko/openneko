package assets

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type composeServiceForTest struct {
	Ports       []string                     `yaml:"ports"`
	Expose      []string                     `yaml:"expose"`
	Environment map[string]string            `yaml:"environment"`
	DependsOn   map[string]composeDepForTest `yaml:"depends_on"`
	Volumes     []string                     `yaml:"volumes"`
}

func TestPackagedComposeHasNoBackupService(t *testing.T) {
	core, raw := readComposeForTest(t, "core.yml")
	for _, retired := range []string{"OPENNEKO_BACKUP", "PGBACKREST", "pgbackrest", "archive_command"} {
		if strings.Contains(raw, retired) {
			t.Fatalf("packaged Compose still references retired backup setting %q", retired)
		}
	}
	for _, name := range []string{"records-db", "neko-backup", "neko-restore", "records-graphjin", "records-watch-graphjin"} {
		if _, exists := core.Services[name]; exists {
			t.Fatalf("packaged Compose still defines retired service %s", name)
		}
	}
}

type composeDepForTest struct {
	Condition string `yaml:"condition"`
}

type composeFileForTest struct {
	Services map[string]composeServiceForTest `yaml:"services"`
}

func readComposeForTest(t *testing.T, name string) (composeFileForTest, string) {
	t.Helper()
	raw, err := fs.ReadFile(ComposeFS, "compose/"+name)
	if err != nil {
		t.Fatal(err)
	}
	var doc composeFileForTest
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	return doc, string(raw)
}

// repoRootForTest walks up from the test's working directory until it finds the
// directory holding the top-level compose.yml.
func repoRootForTest(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "compose.yml")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("could not locate repo root: no compose.yml found walking up from the test directory")
		}
		dir = parent
	}
}

// TestDevComposeExposesOnlyWebToHost guards the top-level (development) Compose
// files that run on the Linux host. web is the only service allowed to publish
// on all interfaces (0.0.0.0); every other host-published port must stay bound
// to the 127.0.0.1 loopback, so only web is reachable from the LAN. Globbing
// compose*.yml means any new overlay is covered automatically.
func TestDevComposeExposesOnlyWebToHost(t *testing.T) {
	const webPublish = "${OPENNEKO_WEB_BIND_ADDRESS:-0.0.0.0}:${OPENNEKO_PORT:-3000}:8080"

	files, err := filepath.Glob(filepath.Join(repoRootForTest(t), "compose*.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no top-level compose*.yml files found")
	}

	sawWeb := false
	for _, path := range files {
		name := filepath.Base(path)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var doc composeFileForTest
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for service, spec := range doc.Services {
			for _, entry := range spec.Ports {
				if service == "web" {
					if entry != webPublish {
						t.Fatalf("%s: web publishes %q, want only %q", name, entry, webPublish)
					}
					sawWeb = true
					continue
				}
				if !strings.HasPrefix(entry, "127.0.0.1:") {
					t.Fatalf("%s: service %q publishes host port %q on a non-loopback interface; only web may bind the LAN", name, service, entry)
				}
			}
		}
	}
	if !sawWeb {
		t.Fatal("expected the web service to publish its host port in the top-level compose files")
	}
}

func TestPackagedComposeExposesOnlyWebToLAN(t *testing.T) {
	core, _ := readComposeForTest(t, "core.yml")
	for name, service := range core.Services {
		if name == "web" {
			want := "${OPENNEKO_WEB_BIND_ADDRESS:-0.0.0.0}:${OPENNEKO_PORT:-3000}:8080"
			if len(service.Ports) != 1 || service.Ports[0] != want {
				t.Fatalf("web ports = %v, want only %q", service.Ports, want)
			}
			continue
		}
		if len(service.Ports) != 0 {
			t.Fatalf("packaged service %s unexpectedly publishes host ports: %v", name, service.Ports)
		}
	}

	demo, _ := readComposeForTest(t, "demo.yml")
	for name, service := range demo.Services {
		if len(service.Ports) != 0 {
			t.Fatalf("demo.yml service %s unexpectedly publishes host ports: %v", name, service.Ports)
		}
	}
}

func TestPackagedComposeKeepsRuntimeTrafficOnDockerNetwork(t *testing.T) {
	core, _ := readComposeForTest(t, "core.yml")
	bundled, _ := readComposeForTest(t, "bundled-db.yml")
	for service, ports := range map[string][]string{
		"neko-db":        bundled.Services["neko-db"].Expose,
		"openneko-serve": core.Services["openneko-serve"].Expose,
	} {
		want := map[string][]string{"neko-db": {"5432"}, "openneko-serve": {"8080"}}[service]
		if !reflect.DeepEqual(ports, want) {
			t.Fatalf("%s expose = %v, want internal ports %v", service, ports, want)
		}
	}
	if len(bundled.Services["neko-db"].Ports) != 0 {
		t.Fatalf("bundled neko-db publishes host ports: %v", bundled.Services["neko-db"].Ports)
	}

	migrate := bundled.Services["neko-migrate"]
	if migrate.Environment["NEKO_PG_HOST"] != "neko-db" {
		t.Fatalf("bundled migration host = %q, want Docker service neko-db", migrate.Environment["NEKO_PG_HOST"])
	}
	if core.Services["web"].DependsOn["openneko-serve"].Condition != "service_started" {
		t.Fatal("web must start after openneko-serve is started")
	}
}

func TestServeHoldsNoControlZoneSecrets(t *testing.T) {
	root := repoRootForTest(t)
	type service struct {
		Environment map[string]any `yaml:"environment"`
		EnvFile     any            `yaml:"env_file"`
		Volumes     []string       `yaml:"volumes"`
		Secrets     []any          `yaml:"secrets"`
	}
	forbidden := func(name string) bool {
		upper := strings.ToUpper(name)
		switch {
		case upper == "NEKO_PG_PASSWORD", upper == "NEKO_SECRET_KEY", upper == "NEKO_DATABASE_URL", upper == "DATABASE_URL":
			return true
		case strings.Contains(upper, "PASSWORD"), strings.HasSuffix(upper, "_API_KEY"), strings.Contains(upper, "SECRET"):
			return true
		}
		for _, provider := range []string{"OPENAI", "ANTHROPIC", "GEMINI", "GOOGLE", "VERTEX", "AWS", "BEDROCK", "AZURE", "MISTRAL", "GROQ", "COHERE", "DEEPSEEK", "XAI", "OPENROUTER", "TOGETHER"} {
			if strings.HasPrefix(upper, provider+"_") {
				return true
			}
		}
		return false
	}
	for _, name := range []string{"compose.yml", "apps/openneko/assets/compose/core.yml", "recipes/sandbox/compose.yml"} {
		raw, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Services map[string]service `yaml:"services"`
		}
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		serve, ok := doc.Services["openneko-serve"]
		if !ok {
			t.Fatalf("%s has no openneko-serve service", name)
		}
		if serve.EnvFile != nil {
			t.Fatalf("%s: openneko-serve reads an env_file", name)
		}
		if !onlySandboxKey(serve.Secrets) {
			t.Fatalf("%s: openneko-serve mounts secrets %v; only the sandbox key goes to serve", name, serve.Secrets)
		}
		for key, value := range serve.Environment {
			if forbidden(key) {
				t.Fatalf("%s: openneko-serve names %s", name, key)
			}
			if key == "NEKO_PG_USER" && value != nil {
				t.Fatalf("%s: openneko-serve logs in as %v", name, value)
			}
		}
		for _, mount := range serve.Volumes {
			source := strings.SplitN(mount, ":", 2)[0]
			if strings.Contains(source, "openneko-config") || strings.Contains(source, "OPENNEKO_CONFIG_VOLUME") {
				t.Fatalf("%s: openneko-serve mounts the config volume (%s), which holds the secret-key and the database password", name, mount)
			}
		}
		if name != "recipes/sandbox/compose.yml" {
			if got := serve.Environment["OPENNEKO_SERVE_CREDENTIALS"]; got != "/credentials" {
				t.Fatalf("%s: openneko-serve OPENNEKO_SERVE_CREDENTIALS = %v", name, got)
			}
			if _, ok := doc.Services["openneko-serve-init"]; !ok {
				t.Fatalf("%s has no openneko-serve-init step", name)
			}
		}
	}
}

func TestServeLoginsAreInAMemoryVolume(t *testing.T) {
	root := repoRootForTest(t)
	for _, name := range []string{"compose.yml", "apps/openneko/assets/compose/core.yml"} {
		raw, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Services map[string]composeParityService `yaml:"services"`
			Volumes  map[string]struct {
				DriverOpts map[string]string `yaml:"driver_opts"`
			} `yaml:"volumes"`
		}
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		if opts := doc.Volumes["openneko-serve-memory"].DriverOpts; opts["type"] != "tmpfs" || !strings.Contains(opts["o"], "mode=0700") {
			t.Fatalf("%s: openneko-serve-memory must be a private memory volume, got %v", name, opts)
		}
		serve, keys, step := doc.Services["openneko-serve"], doc.Services["openneko-serve-keys"], doc.Services["openneko-serve-init"]
		if !slices.Contains(serve.Volumes, "openneko-serve-memory:/credentials:ro") {
			t.Fatalf("%s: openneko-serve must read its logins from the memory volume: %v", name, serve.Volumes)
		}
		if serve.DependsOn["openneko-serve-keys"].Condition != "service_healthy" {
			t.Fatalf("%s: openneko-serve must start after its logins are in the memory volume", name)
		}
		if !slices.Contains(keys.Volumes, "openneko-serve-memory:/credentials") || !slices.Contains(keys.Command, "--hold") ||
			keys.Restart != "unless-stopped" || keys.Healthcheck == nil || len(keys.Profiles) != 0 {
			t.Fatalf("%s: openneko-serve-keys must hold the memory volume and write the logins at each start: %+v", name, keys)
		}
		for _, service := range []composeParityService{serve, keys} {
			for _, mount := range service.Volumes {
				if strings.HasPrefix(mount, "openneko-serve-credentials:") {
					t.Fatalf("%s: a running service mounts the old disk volume: %s", name, mount)
				}
			}
		}
		if slices.Contains(step.Command, "--dir") || step.Environment["OPENNEKO_OLD_SERVE_CREDENTIALS"] != "/old-credentials" ||
			!slices.Contains(step.Volumes, "openneko-serve-credentials:/old-credentials") {
			t.Fatalf("%s: the serve step must write no login and must delete the old ones: %+v", name, step)
		}
	}
}

func TestWebAndServeReadTheirKeysFromSecretFiles(t *testing.T) {
	root := repoRootForTest(t)
	for _, name := range []string{"compose.yml", "compose.dev.yml", "apps/openneko/assets/compose/core.yml", "recipes/sandbox/compose.yml"} {
		raw, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Services map[string]struct {
				Environment map[string]any `yaml:"environment"`
			} `yaml:"services"`
		}
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, service := range []string{"web", "openneko-serve"} {
			for _, key := range []string{"OPENNEKO_SANDBOX_KEY", "NEKO_EMBEDDING_API_KEY"} {
				if _, ok := doc.Services[service].Environment[key]; ok {
					t.Errorf("%s: %s gets %s in its environment; give it %s_FILE", name, service, key, key)
				}
			}
		}
	}
}

// TestServeKeepsItsFoldersOnVolumes: the image's HOME is /, which serve
// cannot write, so each folder that serve makes at start must be set and
// lie on a volume. Web stages agent runs in the folder serve reads.
func TestServeKeepsItsFoldersOnVolumes(t *testing.T) {
	root := repoRootForTest(t)
	type service struct {
		Environment map[string]any `yaml:"environment"`
		Volumes     []string       `yaml:"volumes"`
	}
	for _, name := range []string{"compose.yml", "apps/openneko/assets/compose/core.yml"} {
		raw, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Services map[string]service `yaml:"services"`
		}
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		serve, web := doc.Services["openneko-serve"], doc.Services["web"]
		for _, env := range []string{"OPENNEKO_AGENT_RUNS_DIR", "OPENNEKO_FILES_DIR", "OPENNEKO_FILES_INDEX_DIR"} {
			dir, _ := serve.Environment[env].(string)
			onVolume := false
			for _, v := range serve.Volumes {
				parts := strings.Split(v, ":")
				if len(parts) >= 2 && dir != "" && (dir == parts[1] || strings.HasPrefix(dir, strings.TrimSuffix(parts[1], "/")+"/")) {
					onVolume = true
				}
			}
			if !onVolume {
				t.Errorf("%s: serve sets %s to %q, which is on none of its volumes %v", name, env, dir, serve.Volumes)
			}
		}
		if serve.Environment["OPENNEKO_AGENT_RUNS_DIR"] != web.Environment["OPENNEKO_AGENT_RUNS_DIR"] {
			t.Errorf("%s: serve reads agent runs in %v, web stages them in %v", name, serve.Environment["OPENNEKO_AGENT_RUNS_DIR"], web.Environment["OPENNEKO_AGENT_RUNS_DIR"])
		}
	}
}

func TestWebKnowsTheAddressItIsPublishedOn(t *testing.T) {
	root := repoRootForTest(t)
	for _, name := range []string{"compose.yml", "apps/openneko/assets/compose/core.yml"} {
		raw, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Services map[string]struct {
				Environment map[string]any `yaml:"environment"`
				Ports       []string       `yaml:"ports"`
			} `yaml:"services"`
		}
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		web := doc.Services["web"]
		published, _ := web.Environment["OPENNEKO_WEB_PUBLISHED_ADDRESS"].(string)
		if len(web.Ports) != 1 || published == "" || !strings.HasPrefix(web.Ports[0], published+":") {
			t.Errorf("%s: web publishes on %v but reads OPENNEKO_WEB_PUBLISHED_ADDRESS %q", name, web.Ports, published)
		}
	}
}
