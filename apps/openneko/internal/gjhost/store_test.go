package gjhost

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/dosco/graphjin/serv/v3"
	"github.com/jackc/pgx/v5"

	"github.com/open-neko/neko/apps/openneko/internal/testpg"
	"github.com/open-neko/neko/apps/openneko/internal/testsock"
)

const storedDoc = `
disable_production_security: true
roles:
  - name: user
  - name: admin
identity:
  user_id_claim: sub
  role_claims: [role]
  admin_roles: [admin]
sources: []
`

func TestStartReadsTheStoredConfig(t *testing.T) {
	url := testpg.URL(t)
	dropStore := func() {
		conn, err := pgx.Connect(context.Background(), url)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close(context.Background())
		if _, err := conn.Exec(context.Background(), "drop schema if exists _graphjin cascade"); err != nil {
			t.Fatal(err)
		}
	}
	dropStore()
	t.Cleanup(dropStore)
	store := Store{URL: url, SealKey: strings.Repeat("ab", 32), JWTSecret: "c2VjcmV0LXNlY3JldC1zZWNyZXQtc2VjcmV0LXNlY3JldA=="}
	dir := testsock.Dir(t)
	file := seedConfig(t, dir)
	sock := dir + "/gj.sock"
	ctx := context.Background()

	in, err := start(file, "unix:"+sock, store, io.Discard)
	if err != nil {
		t.Fatalf("an empty store must fall back to the file: %v", err)
	}
	stop(in, time.Second)

	if err := serv.ValidateStoredConfig(storedDoc); err != nil {
		t.Fatal(err)
	}
	if err := serv.WriteStoredConfig(ctx, store.URL, store.SealKey, storedDoc); err != nil {
		t.Fatal(err)
	}
	var log syncBuffer
	in, err = start(file, "unix:"+sock, store, &log)
	if err != nil {
		t.Fatal(err)
	}
	defer stop(in, time.Second)
	if !strings.Contains(log.String(), "the stored configuration") {
		t.Fatalf("GraphJin did not start from the store: %s", log.String())
	}
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", sock)
	}}}
	res, err := client.Get("http://graphjin/health")
	if err != nil {
		t.Fatalf("the engine does not answer: %v", err)
	}
	res.Body.Close()

	changed := strings.Replace(storedDoc, "- name: admin", "- name: admin\n  - name: member", 1)
	if err := serv.WriteStoredConfig(ctx, store.URL, store.SealKey, changed); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-in.done:
		if !errors.Is(err, errStoredConfigChanged) {
			t.Fatalf("the engine stopped with %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the engine did not notice the new stored configuration")
	}
}
