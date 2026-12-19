package webfront

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/open-neko/neko/apps/openneko/internal/llm"
	"github.com/open-neko/neko/apps/openneko/internal/testsock"
	"github.com/open-neko/openneko/apps/ax-harness/keydoor"
	"github.com/open-neko/openneko/apps/ax-harness/serve"
)

func TestTheRunnerCallCarriesNoSecretAndNoDatabaseURL(t *testing.T) {
	clearAxEnv(t, nil)
	t.Setenv("OPENNEKO_DATABASE_URL", "postgres://neko:planted-db-password@db.internal:5432/neko")
	t.Setenv("NEKO_PG_PASSWORD", "planted-db-password")
	t.Setenv("NEKO_SECRET_KEY", "planted-secret-key")
	t.Setenv("OPENNEKO_JOBS_WAKE_TOKEN", "planted-tick-key")
	dir := testsock.Dir(t)
	socket := filepath.Join(dir, "serve.sock")
	ln, err := serve.Listen(socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close(); os.RemoveAll(dir) })
	serveDoor(t, socket)
	frames := make(chan string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		line, _ := bufio.NewReaderSize(conn, 1<<20).ReadString('\n')
		frames <- line
		_, _ = conn.Write([]byte(`{"type":"exit","code":1,"error":"the test runner stops here"}` + "\n"))
	}()

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	door := &llm.KeyDoor{}
	path := keydoor.SocketPath(os.Getenv, socket)
	if _, err := llm.ListenDoor(ctx, path, door); err != nil {
		t.Fatal(err)
	}
	a := &API{Door: door, doorPath: path}
	ws, err := turnWorkspace("org-frame", "thread-frame", "run-frame")
	if err != nil {
		t.Skipf("workspace: %v", err)
	}
	_, _ = a.runAgentCore(ctx, agentCoreInput{
		Backend: &llm.AxBackendConfig{Route: llm.AxModelRoute{Provider: "openai", Model: "model-a"}}, Prompt: "Find reference",
		OrgID: "org-frame", ThreadID: "thread-frame", RunID: "run-frame",
		Workspace: ws, Keys: map[string]string{"MODEL_API_KEY": "planted-model-key"}, Socket: socket,
		NativeDelegationOff: true,
		FilesEnabled:        func() bool { return false },
		toolBackend:         func(turnBinding) toolBackend { return &fakeTools{reply: []any{}} },
		withoutScriptData:   true,
		Emit:                func(context.Context, any) error { return nil },
	})
	var frame string
	select {
	case frame = <-frames:
	case <-time.After(30 * time.Second):
		t.Fatal("the runner got no start frame")
	}
	if !strings.Contains(frame, `"type":"start"`) || !strings.Contains(frame, keydoor.TokenPrefix) {
		t.Fatalf("the frame is not a start frame with a door token: %.200s", frame)
	}
	for _, planted := range []string{"planted-model-key", "planted-db-password", "planted-secret-key", "planted-tick-key", "postgres://", "db.internal"} {
		if strings.Contains(frame, planted) {
			t.Errorf("the runner call carries %q", planted)
		}
	}
}
