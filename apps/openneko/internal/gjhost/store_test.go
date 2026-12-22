package gjhost

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/open-neko/neko/apps/openneko/internal/testpg"
	"github.com/open-neko/neko/apps/openneko/internal/testsock"
)

func TestStartServesTheStoredConfigAndStopsOnANewOne(t *testing.T) {
	dir := testsock.Dir(t)
	file := seedConfig(t, dir)
	for _, name := range LegacyFiles {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	sock := dir + "/gj.sock"
	var log syncBuffer
	in, err := start(file, "unix:"+sock, StoreFromEnv(), &log)
	if err != nil {
		t.Fatal(err)
	}
	defer stop(in, time.Second)
	if !strings.Contains(log.String(), VersionLine) || !strings.Contains(log.String(), "graphjin listening") {
		t.Fatalf("the child did not report its version: %s", log.String())
	}
	for _, name := range LegacyFiles {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("the old file %s is still there: %v", name, err)
		}
	}
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", sock)
	}}}
	for _, route := range accountRoutes {
		res, err := client.Post("http://graphjin"+route, "application/json", strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("%s answers %d, want 404", route, res.StatusCode)
		}
	}
	res, err := client.Get("http://graphjin/api/v1/setup/details")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		t.Error("the table access route is gone")
	}

	writeDoc(t, strings.Replace(readDoc(t), "default_limit: 20", "default_limit: 7", 1))
	select {
	case err := <-in.done:
		if !errors.Is(err, errStoredConfigChanged) {
			t.Fatalf("the engine stopped with %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the engine did not notice the new stored configuration")
	}
}

func TestStartNeedsAStoredConfig(t *testing.T) {
	store := Store{URL: testpg.Database(t), SealKey: strings.Repeat("ab", 32), JWTSecret: testJWTSecret}
	if _, err := start(filepath.Join(t.TempDir(), "agentic.yml"), "unix:"+testsock.Dir(t)+"/gj.sock", store, io.Discard); err == nil || !strings.Contains(err.Error(), "holds no configuration") {
		t.Fatalf("an empty store gave %v", err)
	}
	if _, err := start(filepath.Join(t.TempDir(), "agentic.yml"), "unix:x", Store{}, io.Discard); err == nil {
		t.Fatal("a start with no store login must fail")
	}
}

func TestCheckStoredAcceptsTheShippedSeeds(t *testing.T) {
	for _, seed := range []string{"customer.sources.example.yml", "dev.example.yml", "dev.sources.example.yml"} {
		doc, err := StoredDocument([]byte(shippedSeed(t, seed)))
		if err != nil {
			t.Fatal(err)
		}
		if err := CheckStored(string(doc), testJWTSecret, t.TempDir()); err != nil {
			t.Fatalf("%s: %v", seed, err)
		}
	}
	if err := CheckStored("mode: prod\n", testJWTSecret, t.TempDir()); err == nil {
		t.Fatal("a fixed setting passed the check")
	}
}

func TestLoadStoredKeepsGraphJinsOwnAgentPartsOff(t *testing.T) {
	doc := `agent:
  enabled: true
  lead:
    enabled: true
memory:
  enabled: true
tasks:
  enabled: true
threads:
  enabled: true
watches:
  enabled: true
  runner: all
roles:
  - name: user
  - name: admin
sources: []
`
	conf, err := loadStored(doc, testJWTSecret, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if conf.Agent.Enabled || conf.Agent.Lead.Enabled || conf.Memory.Enabled || conf.Core.Tasks.Enabled ||
		conf.Core.Threads.Enabled || conf.Core.Watches.Enabled {
		t.Fatalf("a stored document turned on a part of DeepORG that OpenNeko keeps off: agent %v lead %v memory %v tasks %v threads %v watches %v",
			conf.Agent.Enabled, conf.Agent.Lead.Enabled, conf.Memory.Enabled, conf.Core.Tasks.Enabled,
			conf.Core.Threads.Enabled, conf.Core.Watches.Enabled)
	}
	if !conf.Core.Artifacts.Enabled {
		t.Fatal("the artifact store is off, so DeepORG does not watch the store")
	}
}

func TestStartWithNoArtifactStoreStillStopsOnANewConfig(t *testing.T) {
	t.Setenv(ArtifactStoreEnv, "off")
	dir := testsock.Dir(t)
	file := seedConfig(t, dir)
	var log syncBuffer
	in, err := start(file, "unix:"+dir+"/gj.sock", StoreFromEnv(), &log)
	if err != nil {
		t.Fatal(err)
	}
	defer stop(in, time.Second)
	if in.gj.GetGraphJin() == nil {
		t.Fatal("the engine has no query engine")
	}
	writeDoc(t, strings.Replace(readDoc(t), "default_limit: 20", "default_limit: 7", 1))
	select {
	case err := <-in.done:
		if !errors.Is(err, errStoredConfigChanged) {
			t.Fatalf("the engine stopped with %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the engine did not notice the new stored configuration")
	}
}

func TestLoadStoredTurnsTheArtifactStoreOffOnRequest(t *testing.T) {
	doc := "roles:\n  - name: user\nsources: []\n"
	for value, want := range map[string]bool{"": true, "on": true, "off": false, "OFF": false, "false": false, "0": false} {
		t.Setenv(ArtifactStoreEnv, value)
		conf, err := loadStored(doc, testJWTSecret, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if conf.Core.Artifacts.Enabled != want {
			t.Errorf("%s=%q: artifact store on is %v, want %v", ArtifactStoreEnv, value, conf.Core.Artifacts.Enabled, want)
		}
	}
}

func TestLoadStoredKeepsTheDevDefaultsOffUnlessTheConfigSetsThem(t *testing.T) {
	conf, err := loadStored("roles:\n  - name: user\nsources: []\n", testJWTSecret, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := conf.MCP
	if m.AllowSchemaReload || m.AllowSchemaUpdates || m.AllowWorkflowUpdates || m.AllowWorkflowExecution || m.AllowDevTools {
		t.Errorf("a dev default is on: %+v", m)
	}
	pinned, err := pinDevDefaults("mcp:\n  allow_dev_tools: true\n  allow_mutations: true\n")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"allow_dev_tools: true", "allow_mutations: true", "allow_schema_updates: false", "allow_schema_reload: false", "allow_workflow_updates: false", "allow_workflow_execution: false"} {
		if !strings.Contains(pinned, want) {
			t.Errorf("pinned config lacks %q:\n%s", want, pinned)
		}
	}
}
