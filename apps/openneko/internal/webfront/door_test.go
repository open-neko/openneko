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

// linesEnding waits for the progress lines to end with want. The client
// library can handle a progress message after the call returns.
func (c *doorClient) linesEnding(want string) string {
	deadline := time.Now().Add(5 * time.Second)
	for {
		lines := strings.Join(c.lines(), "|")
		if strings.HasSuffix(lines, want) || time.Now().After(deadline) {
			return lines
		}
		time.Sleep(10 * time.Millisecond)
	}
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
			if w.Code != http.StatusUnauthorized || !strings.Contains(w.Header().Get("WWW-Authenticate"), `resource_metadata="https://neko.example/.well-known/oauth-protected-resource/api/v1/mcp"`) {
				t.Fatalf("%v: %d %s", header, w.Code, w.Body)
			}
		}
	})

	t.Run("one request with no handshake gets an answer", func(t *testing.T) {
		header := sessionCookie("member")
		header["Content-Type"] = "application/json"
		header["Accept"] = "application/json, text/event-stream"
		w := call(f, "POST", doorPath, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, header)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"name":"delegate_task"`) {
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
		if strings.Join(names, ",") != "continue_task,delegate_task,get_task_result,list_workflows,run_workflow" {
			t.Fatalf("tools %v", names)
		}

		res, out := doorCall(t, c, "delegate_task", map[string]any{"task": "Which orders are open?"})
		threadID, _ := out["task_id"].(string)
		if res.IsError || out["status"] != "completed" || out["answer"] != "Five orders are open.\nThe largest is order 7." || !isUUID(threadID) {
			t.Fatalf("%s %v", doorText(res), out)
		}
		if doorText(res) != ("Five orders are open.\nThe largest is order 7.\n\n[status: completed; task_id: " + threadID + "]") {
			t.Fatalf("text %q", doorText(res))
		}
		if want := "|Reading the orders|Five orders are open.|The largest is order 7."; !strings.HasSuffix(c.linesEnding(want), want) {
			t.Fatalf("progress %q", c.lines())
		}
		runID := got.RunID
		if !strings.Contains(got.UserMessage, "Which orders are open?") {
			t.Fatalf("core input %q", got.UserMessage)
		}
		if row := rowText(t, db, `select t.channel || ':' || t.created_by_user_id || ':' || r.actor_user_id || ':' || r.actor_role
			from work_run r join work_thread t on t.id = r.thread_id where r.id = $1`, runID); row != "door:member:member:member" {
			t.Fatalf("row %s", row)
		}

		_, again := doorCall(t, c, "continue_task", map[string]any{"message": "And the smallest?", "task_id": threadID})
		if again["task_id"] != threadID || got.RunID == runID || got.ThreadID != threadID || again["status"] != "completed" {
			t.Fatalf("continue %v", again)
		}
		if res, _ := doorCall(t, c, "continue_task", map[string]any{"message": "No task", "task_id": ""}); !res.IsError {
			t.Fatalf("continue with no task: %s", doorText(res))
		}
		res, state := doorCall(t, c, "get_task_result", map[string]any{"task_id": threadID})
		if state["status"] != "completed" || state["answer"] != out["answer"] || state["task_id"] != threadID {
			t.Fatalf("get_task_result %v", state)
		}

		seed(t, db, `insert into action_request (org_id, work_run_id, scope, kind, summary, risk_level, status, payload)
			values ('org', $1, 'internal', 'group_admin', 'Create the group Planning', 'low', 'pending_approval',
			'{"action":"create_group","name":"Planning"}')`, runID)
		res, state = doorCall(t, c, "get_task_result", map[string]any{"task_id": threadID})
		if state["waiting_approvals"] != float64(1) || !strings.HasSuffix(doorText(res), "\n\n[action: Change a group; state: pending_approval]\nCreate the group Planning\n- name: Planning\n- action: create_group") {
			t.Fatalf("a waiting action: %s %v", doorText(res), state)
		}
		seed(t, db, `update action_request set status = 'rejected', rejection_reason = 'Not this quarter' where work_run_id = $1`, runID)
		res, state = doorCall(t, c, "get_task_result", map[string]any{"task_id": threadID})
		if state["waiting_approvals"] != float64(0) || !strings.Contains(doorText(res), "\n\n[action: Change a group; state: rejected; reason: Not this quarter]\nCreate the group Planning\n") {
			t.Fatalf("a rejected action: %s %v", doorText(res), state)
		}

		other := connectDoor(t, srv.URL, sessionCookie("other"))
		for tool, args := range map[string]map[string]any{
			"get_task_result": {"task_id": threadID},
			"continue_task":   {"message": "Mine now", "task_id": threadID},
		} {
			if res, _ := doorCall(t, other, tool, args); !res.IsError || !strings.Contains(doorText(res), "not found") {
				t.Fatalf("%s as another person: %s", tool, doorText(res))
			}
		}
		if res, _ := doorCall(t, c, "continue_task", map[string]any{"message": "Into a web chat", "task_id": threadMine}); !res.IsError {
			t.Fatalf("the door wrote into a web thread: %s", doorText(res))
		}
		if res, _ := doorCall(t, c, "delegate_task", map[string]any{"task": "  "}); !res.IsError || doorText(res) != "the task text is required" {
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
		res, out := doorCall(t, c, "delegate_task", map[string]any{"task": "Try"})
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
			_, err := c.CallTool(ctx, &mcp.CallToolParams{Name: "delegate_task", Arguments: map[string]any{"task": "A long job"}})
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
