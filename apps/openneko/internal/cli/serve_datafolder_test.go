package cli

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/open-neko/neko/apps/openneko/internal/filestore"
	"github.com/open-neko/neko/apps/openneko/internal/statestore"
	"github.com/open-neko/neko/apps/openneko/internal/testpg"
)

func TestTheDataServiceKeepsTheDeepORGFolderOnlyInSharedMode(t *testing.T) {
	env := map[string]string{}
	getenv := func(k string) string { return env[k] }
	if c, err := dataStateBucket(getenv, "data-secret", "/gj/agentic.yml"); c != nil || err != nil {
		t.Fatalf("a laptop got a state bucket: %v %v", c, err)
	}
	env[statestore.ModeEnv], env[statestore.BucketEnv] = "shared", "s3://bucket/state"
	if c, err := dataStateBucket(getenv, "", "/gj/agentic.yml"); c != nil || err != nil {
		t.Fatalf("a sidecar serve got a state bucket: %v %v", c, err)
	}
	if c, err := dataStateBucket(getenv, "data-secret", "/gj/agentic.yml"); c == nil || err != nil || c.Bucket != "s3://bucket/state" {
		t.Fatalf("a data service got no state bucket: %v %v", c, err)
	}
	if slices.Contains(filesGrants(func(string) string { return "" }), stateFileGrants[0]) {
		t.Fatal("a laptop files role got the state file grant")
	}
	if !slices.Contains(filesGrants(getenv), stateFileGrants[0]) {
		t.Fatal("a shared files role got no state file grant")
	}
}

func TestTheDataServiceGetsTheDeepORGFolderFromTheBucket(t *testing.T) {
	pool := testpg.Pool(t, "0184_state_store.sql")
	ctx := context.Background()
	bucketDir := t.TempDir()
	store, err := filestore.Open(ctx, filestore.Config{Dir: bucketDir})
	if err != nil {
		t.Fatal(err)
	}
	webDir := t.TempDir()
	for rel, body := range map[string]string{"api/orders.yml": "orders", ".openneko-graphjin-restart": "token"} {
		p := filepath.Join(webDir, filepath.FromSlash(rel))
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	web := &statestore.Folders{Pool: pool, Store: store, List: []statestore.Folder{statestore.DeepORGFolder(webDir)}}
	if _, err := web.Push(ctx); err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	runCtx, cancel := context.WithCancel(ctx)
	done, err := keepDeepORGFolder(runCtx, io.Discard, pool, networkStart{GraphJinConfig: filepath.Join(dataDir, "agentic.yml"),
		StateBucket: &filestore.Config{Dir: bucketDir}})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dataDir, "api", "orders.yml")); err != nil || string(b) != "orders" {
		t.Errorf("the data service did not get the API file: %q %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, ".openneko-graphjin-restart")); !os.IsNotExist(err) {
		t.Errorf("the data service got a signal file of web: %v", err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
