package webfront

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type headerTransport map[string]string

func (h headerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	for k, v := range h {
		r.Header.Set(k, v)
	}
	return http.DefaultTransport.RoundTrip(r)
}

type doorClient struct {
	*mcp.ClientSession
	mu       sync.Mutex
	progress []string
}

func (c *doorClient) lines() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.progress...)
}

func connectDoor(t *testing.T, url string, header map[string]string) *doorClient {
	t.Helper()
	c := &doorClient{}
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, &mcp.ClientOptions{
		ProgressNotificationHandler: func(_ context.Context, req *mcp.ProgressNotificationClientRequest) {
			c.mu.Lock()
			c.progress = append(c.progress, req.Params.Message)
			c.mu.Unlock()
		}})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: url + doorPath,
		HTTPClient: &http.Client{Transport: headerTransport(header)}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	c.ClientSession = session
	return c
}

func doorCall(t *testing.T, c *doorClient, tool string, args map[string]any) (*mcp.CallToolResult, map[string]any) {
	t.Helper()
	params := &mcp.CallToolParams{Name: tool, Arguments: args}
	params.SetProgressToken("p1")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := c.CallTool(ctx, params)
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	structured, _ := res.StructuredContent.(map[string]any)
	return res, structured
}

func doorText(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if text, ok := c.(*mcp.TextContent); ok {
			b.WriteString(text.Text)
		}
	}
	return b.String()
}

func TestDoor(t *testing.T) {
	f, db := signedInChatFront(t)
	a := f.API
	a.turnResolve = fixedBackend("http://unused")
	var got agentCoreInput
	a.turnCore = func(ctx context.Context, in agentCoreInput) (axRunResult, error) {
		got = in
		_ = in.Emit(ctx, statusEvent("Reading the orders"))
		_ = in.Emit(ctx, jsObjOf("type", "message", "role", "assistant", "content", "Five orders are open.\nThe largest "))
		_ = in.Emit(ctx, jsObjOf("type", "message", "role", "assistant", "content", "is order 7."))
		return axRunResult{Status: "completed", FinalText: "Five orders are open.\nThe largest is order 7."}, nil
	}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)

	t.Run("no sign-in is refused", func(t *testing.T) {
		for _, header := range []map[string]string{nil, {"Authorization": "Bearer onk_dev_000000000000_" + strings.Repeat("a", 43)}} {
			w := call(f, "POST", doorPath, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, header)
			if w.Code != http.StatusUnauthorized || w.Header().Get("WWW-Authenticate") != "Bearer" {
				t.Fatalf("%v: %d %s", header, w.Code, w.Body)
			}
		}
	})

	t.Run("one request with no handshake gets an answer", func(t *testing.T) {
		header := sessionCookie("member")
		header["Content-Type"] = "application/json"
		header["Accept"] = "application/json, text/event-stream"
		w := call(f, "POST", doorPath, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, header)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"name":"ask"`) {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		delete(header, "Accept")
		if w := call(f, "POST", doorPath, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, header); w.Code != http.StatusBadRequest {
			t.Fatalf("no accept header: %d %s", w.Code, w.Body)
		}
	})

	t.Run("a page of another site is refused", func(t *testing.T) {
		header := sessionCookie("member")
		header["Origin"] = "https://other.example"
		header["Sec-Fetch-Site"] = "cross-site"
		header["Content-Type"] = "application/json"
		if w := call(f, "POST", doorPath, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, header); w.Code != http.StatusForbidden {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	})

	t.Run("a token from the browser opens the door", func(t *testing.T) {
		w := call(f, "POST", "/api/v1/my/door-tokens", `{"name":"Claude Code"}`, sessionCookie("member"))
		body := decode(t, w)
		token, _ := body["token"].(string)
		if w.Code != 200 || !strings.HasPrefix(token, "onk_dev_") || body["endpoint"] != "https://neko.example"+doorPath {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		bearer := map[string]string{"Authorization": "Bearer " + token}
		if w := call(f, "POST", "/api/v1/my/door-tokens", `{}`, bearer); w.Code != http.StatusForbidden {
			t.Fatalf("a token made a token: %d %s", w.Code, w.Body)
		}
		c := connectDoor(t, srv.URL, bearer)
		tools, err := c.ListTools(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, tool := range tools.Tools {
			names = append(names, tool.Name)
		}
		if strings.Join(names, ",") != "ask,get_run,list_workflows,run_workflow" {
			t.Fatalf("tools %v", names)
		}

		res, out := doorCall(t, c, "ask", map[string]any{"message": "Which orders are open?"})
		runID, _ := out["runId"].(string)
		threadID, _ := out["threadId"].(string)
		if res.IsError || out["status"] != "completed" || out["answer"] != "Five orders are open.\nThe largest is order 7." || !isUUID(runID) {
			t.Fatalf("%s %v", doorText(res), out)
		}
		if !strings.HasPrefix(doorText(res), "Five orders are open.\nThe largest is order 7.\n\n[status: completed; thread_id: "+threadID) {
			t.Fatalf("text %q", doorText(res))
		}
		if lines := strings.Join(c.lines(), "|"); !strings.HasSuffix(lines, "|Reading the orders|Five orders are open.|The largest is order 7.") {
			t.Fatalf("progress %q", lines)
		}
		if got.RunID != runID || !strings.Contains(got.UserMessage, "Which orders are open?") {
			t.Fatalf("core input %s %q", got.RunID, got.UserMessage)
		}
		if row := rowText(t, db, `select t.channel || ':' || t.created_by_user_id || ':' || r.actor_user_id || ':' || r.actor_role
			from work_run r join work_thread t on t.id = r.thread_id where r.id = $1`, runID); row != "door:member:member:member" {
			t.Fatalf("row %s", row)
		}

		_, again := doorCall(t, c, "ask", map[string]any{"message": "And the smallest?", "thread_id": threadID})
		if again["threadId"] != threadID || again["runId"] == runID || again["status"] != "completed" {
			t.Fatalf("continue %v", again)
		}
		_, state := doorCall(t, c, "get_run", map[string]any{"run_id": runID})
		if state["status"] != "completed" || state["answer"] != out["answer"] || state["threadId"] != threadID {
			t.Fatalf("get_run %v", state)
		}

		other := connectDoor(t, srv.URL, sessionCookie("other"))
		for tool, args := range map[string]map[string]any{
			"get_run": {"run_id": runID},
			"ask":     {"message": "Mine now", "thread_id": threadID},
		} {
			if res, _ := doorCall(t, other, tool, args); !res.IsError || !strings.Contains(doorText(res), "not found") {
				t.Fatalf("%s as another person: %s", tool, doorText(res))
			}
		}
		if res, _ := doorCall(t, c, "ask", map[string]any{"message": "Into a web chat", "thread_id": threadMine}); !res.IsError {
			t.Fatalf("the door wrote into a web thread: %s", doorText(res))
		}
		if res, _ := doorCall(t, c, "ask", map[string]any{"message": "  "}); !res.IsError || doorText(res) != "message is required" {
			t.Fatalf("empty message: %s", doorText(res))
		}

		list := decode(t, call(f, "GET", "/api/v1/my/door-tokens", "", sessionCookie("member")))
		tokens, _ := list["tokens"].([]any)
		if len(tokens) != 1 {
			t.Fatalf("tokens %v", list)
		}
		id, _ := tokens[0].(map[string]any)["id"].(string)
		if w := call(f, "DELETE", "/api/v1/my/door-tokens/"+id, "", sessionCookie("other")); w.Code != http.StatusNotFound {
			t.Fatalf("another person removed the token: %d", w.Code)
		}
		if w := call(f, "DELETE", "/api/v1/my/door-tokens/"+id, "", sessionCookie("member")); w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		if w := call(f, "POST", doorPath, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, bearer); w.Code != http.StatusUnauthorized {
			t.Fatalf("a removed token still works: %d", w.Code)
		}
	})

	t.Run("a failed run returns its error", func(t *testing.T) {
		a.turnCore = func(ctx context.Context, in agentCoreInput) (axRunResult, error) {
			return axRunResult{Status: "failed", Error: "The model did not answer."}, nil
		}
		c := connectDoor(t, srv.URL, sessionCookie("member"))
		res, out := doorCall(t, c, "ask", map[string]any{"message": "Try"})
		if out["status"] != "failed" || !strings.Contains(doorText(res), "status: failed") {
			t.Fatalf("%s %v", doorText(res), out)
		}
	})

	t.Run("a cancelled call stops its run", func(t *testing.T) {
		started := make(chan string, 1)
		a.turnCore = func(ctx context.Context, in agentCoreInput) (axRunResult, error) {
			started <- in.RunID
			<-ctx.Done()
			return axRunResult{}, ctx.Err()
		}
		c := connectDoor(t, srv.URL, sessionCookie("member"))
		ctx, cancel := context.WithCancel(context.Background())
		failed := make(chan error, 1)
		go func() {
			_, err := c.CallTool(ctx, &mcp.CallToolParams{Name: "ask", Arguments: map[string]any{"message": "A long job"}})
			failed <- err
		}()
		runID := <-started
		cancel()
		if err := <-failed; err == nil {
			t.Fatal("the cancelled call returned a result")
		}
		if status := waitRun(t, db, runID); status == "completed" {
			t.Fatalf("status %s", status)
		}
	})

	t.Run("workflows follow the person's rights", func(t *testing.T) {
		c := connectDoor(t, srv.URL, sessionCookie("member"))
		_, out := doorCall(t, c, "list_workflows", nil)
		if _, ok := out["workflows"].([]any); !ok {
			t.Fatalf("list %v", out)
		}
		if res, _ := doorCall(t, c, "run_workflow", map[string]any{"workflow_id": unknownUUID}); !res.IsError {
			t.Fatalf("an unknown workflow ran: %s", doorText(res))
		}
	})
}

func TestDoorLines(t *testing.T) {
	var l doorLines
	for _, c := range []struct{ in, want string }{{"One", ""}, {" line.\nTwo", "One line."}, {" lines.\n\nThree", "Two lines."}} {
		if got := l.add(c.in); got != c.want {
			t.Errorf("%q: %q", c.in, got)
		}
	}
	if got := l.rest(); got != "Three" || l.rest() != "" {
		t.Errorf("rest %q", got)
	}
}
