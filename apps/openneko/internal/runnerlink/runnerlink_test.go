package runnerlink

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/open-neko/neko/apps/openneko/internal/testsock"
)

const testToken = "ondoor_0123456789abcdef0123456789abcdef01"

func TestDialRefusesAWrongSecretOnEachSide(t *testing.T) {
	srv := httptest.NewServer(&Service{Guard: NewGuard("runner-side"), Turns: nil, Root: t.TempDir()})
	defer srv.Close()
	if _, err := Dial(context.Background(), srv.URL, "core-side"); !errors.Is(err, ErrRefused) {
		t.Fatalf("a wrong core secret: %v", err)
	}
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = (&Guard{secret: "other"}).acceptWithout(w, r)
	}))
	defer fake.Close()
	if _, err := Dial(context.Background(), fake.URL, "shared"); !errors.Is(err, ErrRefused) {
		t.Fatalf("a runner that does not prove the secret: %v", err)
	}
}

func (g *Guard) acceptWithout(w http.ResponseWriter, r *http.Request) (*Link, error) {
	w.Header().Set(proofHeader, sign(g.secret, "runner", r.Header.Get(timeHeader), r.Header.Get(nonceHeader)))
	r.Header.Set(proofHeader, sign(g.secret, "core", r.Header.Get(timeHeader), r.Header.Get(nonceHeader)))
	return g.Accept(w, r)
}

func TestACapturedHandshakeOpensNoOtherConnection(t *testing.T) {
	accepted := make(chan error, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		link, err := NewGuard("shared").Accept(w, r)
		if link != nil {
			_ = link.Close()
		}
		accepted <- err
	}))
	defer srv.Close()
	stamp := itoa(time.Now().Unix())
	nonce := strings.Repeat("a", 64)
	h := http.Header{}
	h.Set(timeHeader, stamp)
	h.Set(nonceHeader, nonce)
	h.Set(proofHeader, sign("shared", "core", stamp, nonce))
	ctx := context.Background()
	replay := func(answer func(challenge string) []byte) error {
		ws, _, err := websocket.Dial(ctx, srv.URL+TurnPath, &websocket.DialOptions{HTTPHeader: h})
		if err != nil {
			t.Fatal(err)
		}
		defer ws.CloseNow()
		_, challenge, err := ws.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_ = ws.Write(ctx, websocket.MessageBinary, answer(string(challenge)))
		_, _, _ = ws.Read(ctx)
		return <-accepted
	}
	var first string
	if err := replay(func(c string) []byte { first = c; return []byte(sign("shared", "core-bind", stamp, nonce+c)) }); err != nil {
		t.Fatalf("the first connection: %v", err)
	}
	if err := replay(func(string) []byte { return []byte(sign("shared", "core-bind", stamp, nonce+first)) }); !errors.Is(err, ErrRefused) {
		t.Fatalf("a replayed handshake opened a link: %v", err)
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

func TestApplyRefusesEscapesLinksAndLargeFiles(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Skip(err)
	}
	tree := NewTree([]string{root})
	for _, f := range []Frame{
		{Type: frameFile, Folder: 0, Path: "../escape", Data: []byte("x")},
		{Type: frameFile, Folder: 0, Path: "/abs", Data: []byte("x")},
		{Type: frameFile, Folder: 0, Path: "a/../../b", Data: []byte("x")},
		{Type: frameFile, Folder: 0, Path: "link/inside", Data: []byte("x")},
		{Type: frameFile, Folder: 0, Path: "link", Data: []byte("x")},
		{Type: frameFile, Folder: 1, Path: "other", Data: []byte("x")},
		{Type: frameFile, Folder: 0, Path: "big", Data: make([]byte, MaxFile+1)},
		{Type: frameGone, Folder: 0, Path: "link/inside"},
	} {
		if err := tree.Apply(f); err == nil {
			t.Errorf("applied %s %q", f.Type, f.Path)
		}
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("a file went outside the folder: %v", entries)
	}
	if err := tree.Apply(Frame{Type: frameFile, Folder: 0, Path: "ok/note.txt", Mode: 0o4755, Data: []byte("hello")}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(root, "ok", "note.txt"))
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o755 || info.Mode()&os.ModeSetuid != 0 {
		t.Fatalf("the applied file: %v %v", info, err)
	}
}

func TestTreeSendsOnlyChangesAndDoesNotEchoApplies(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	tree := NewTree([]string{root})
	var sent []Frame
	collect := func(f Frame) error { sent = append(sent, f); return nil }
	if err := tree.Send(collect); err != nil || len(sent) != 1 {
		t.Fatalf("first send: %v %v", sent, err)
	}
	sent = nil
	if err := tree.Apply(Frame{Type: frameFile, Path: "b.txt", Data: []byte("two")}); err != nil {
		t.Fatal(err)
	}
	if err := tree.Send(collect); err != nil || len(sent) != 0 {
		t.Fatalf("an applied file went back: %v %v", sent, err)
	}
	if err := os.Remove(filepath.Join(root, "a.txt")); err != nil {
		t.Fatal(err)
	}
	if err := tree.Send(collect); err != nil || len(sent) != 1 || sent[0].Type != frameGone || sent[0].Path != "a.txt" {
		t.Fatalf("a removed file: %v %v", sent, err)
	}
}

func TestFoldersDropsNestedFolders(t *testing.T) {
	w := t.TempDir()
	org, up := filepath.Join(w, "org"), filepath.Join(w, "up")
	got := Folders([]string{"OPENNEKO_HARNESS_WORKSPACE_DIR=" + org, "RUN_DIR=" + filepath.Join(org, "runs", "x"), "OPENNEKO_HARNESS_UPLOADS_DIR=" + up, "ARTIFACT_DIR=relative"})
	if strings.Join(got, ",") != up+","+org && strings.Join(got, ",") != org+","+up {
		t.Fatalf("folders: %v", got)
	}
}

type fakeTurns struct {
	t     *testing.T
	start chan string
	door  string
}

func (f *fakeTurns) Handle(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	rd := bufio.NewReader(conn)
	line, err := rd.ReadString('\n')
	if err != nil {
		return
	}
	f.start <- line
	var start struct {
		Environ []string `json:"environ"`
	}
	_ = json.Unmarshal([]byte(line), &start)
	dir := Folders(start.Environ)[0]
	note, _ := os.ReadFile(filepath.Join(dir, "in.txt"))
	_ = os.WriteFile(filepath.Join(dir, "out.txt"), append([]byte("seen "), note...), 0o644)
	_ = os.Remove(filepath.Join(dir, "gone.txt"))
	_ = os.Symlink("/etc/passwd", filepath.Join(dir, "sneaky"))
	if f.door != "" {
		client := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", f.door)
		}}}
		req, _ := http.NewRequest(http.MethodPost, "http://openneko-door/r/primary/chat", strings.NewReader("{}"))
		req.Header.Set("Authorization", "Bearer "+testToken)
		if res, err := client.Do(req); err == nil {
			body, _ := io.ReadAll(res.Body)
			res.Body.Close()
			_, _ = conn.Write([]byte(`{"type":"event","event":{"door":` + string(mustJSON(string(body))) + `,"dir":` + string(mustJSON(dir)) + `}}` + "\n"))
		}
	}
	_, _ = conn.Write([]byte(`{"type":"exit","code":0}` + "\n"))
}

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }

func inJSON(s string) string { return strings.Trim(string(mustJSON(s)), `"`) }

func TestTurnMovesFoldersRewritesPathsAndRoutesTheDoor(t *testing.T) {
	work := t.TempDir()
	coreDir := filepath.Join(work, "core", "org")
	if err := os.MkdirAll(coreDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(coreDir, "in.txt"), []byte("hello"), 0o644)
	_ = os.WriteFile(filepath.Join(coreDir, "gone.txt"), []byte("bye"), 0o644)

	doorSock := filepath.Join(testsock.Dir(t), "door.sock")
	router := &DoorRouter{}
	ln, err := net.Listen("unix", doorSock)
	if err != nil {
		t.Skip(err)
	}
	go func() { _ = http.Serve(ln, router) }()
	defer ln.Close()

	turns := &fakeTurns{t: t, start: make(chan string, 1), door: doorSock}
	runnerRoot := filepath.Join(work, "runner")
	_ = os.MkdirAll(runnerRoot, 0o755)
	srv := httptest.NewServer(&Service{Guard: NewGuard("shared"), Turns: turns, Root: runnerRoot, Door: router})
	defer srv.Close()

	coreDoor := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "door answered "+r.URL.Path)
	})
	start := mustJSON(map[string]any{"type": "start", "spec": map[string]any{"prompt": "work in " + coreDir},
		"environ": []string{"OPENNEKO_HARNESS_WORKSPACE_DIR=" + coreDir}, "model_keys": map[string]string{"MODEL_API_KEY": testToken}})
	turn, err := DialTurn(context.Background(), srv.URL, "shared", start, coreDoor)
	if err != nil {
		t.Fatal(err)
	}
	defer turn.Close()
	got := <-turns.start
	if strings.Contains(got, inJSON(coreDir)) || !strings.Contains(got, inJSON(runnerRoot)) {
		t.Fatalf("the runner got core's paths: %s", got)
	}
	out, _ := io.ReadAll(turn)
	text := string(out)
	if !strings.Contains(text, "door answered /r/primary/chat") {
		t.Fatalf("the door call did not reach core: %s", text)
	}
	if !strings.Contains(text, `"dir":"`+inJSON(coreDir)) {
		t.Fatalf("the runner's path was not turned back: %s", text)
	}
	if !strings.Contains(text, `"type":"exit"`) {
		t.Fatalf("no exit frame: %s", text)
	}
	if b, err := os.ReadFile(filepath.Join(coreDir, "out.txt")); err != nil || string(b) != "seen hello" {
		t.Fatalf("the runner's file did not come back: %q %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(coreDir, "gone.txt")); !os.IsNotExist(err) {
		t.Fatalf("the removed file stays: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(coreDir, "sneaky")); !os.IsNotExist(err) {
		t.Fatalf("a link came back: %v", err)
	}
	if entries, _ := os.ReadDir(runnerRoot); len(entries) != 0 {
		t.Fatalf("the runner kept the turn's folder: %v", entries)
	}
}

func TestDoorRouterRefusesAnUnknownToken(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "http://openneko-door/r/primary/chat", nil)
	req.Header.Set("Authorization", "Bearer "+testToken)
	(&DoorRouter{}).ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status %d", rec.Code)
	}
}
