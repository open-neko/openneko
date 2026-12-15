package webfront

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeComputer answers as the computer service does and records each act.
type fakeComputer struct {
	mu    sync.Mutex
	acts  []map[string]any
	url   string
	files map[string]string
	awake bool
}

func (c *fakeComputer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer computer-key" {
		http.Error(w, `{"error":"bad key"}`, http.StatusUnauthorized)
		return
	}
	parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/v1/computers/"), "/", 2)
	rest := ""
	if len(parts) == 2 {
		rest = parts[1]
	}
	page := func() {
		_ = json.NewEncoder(w).Encode(map[string]string{"url": c.url, "title": "Sign in", "page": "textbox \"Email\" [ref=e1]\ntextbox \"Password\" [ref=e2]"})
	}
	switch {
	case rest == "" && r.Method == http.MethodGet:
		state := "asleep"
		if c.awake {
			state = "awake"
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"state": state, "url": c.url, "title": "Sign in"})
	case rest == "wake":
		c.awake = true
		w.Write([]byte(`{}`))
	case rest == "sleep":
		c.awake = false
		w.Write([]byte(`{}`))
	case rest == "act":
		var act map[string]any
		_ = json.NewDecoder(r.Body).Decode(&act)
		c.acts = append(c.acts, act)
		c.awake = true
		if act["kind"] == "open" {
			c.url = act["url"].(string)
		}
		page()
	case rest == "input":
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		c.acts = append(c.acts, in)
		w.Write([]byte(`{}`))
	case rest == "screen":
		if !c.awake {
			http.Error(w, `{"error":"the computer sleeps"}`, http.StatusConflict)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Write([]byte("jpeg"))
	case rest == "files":
		list := []map[string]any{}
		for name := range c.files {
			list = append(list, map[string]any{"path": name})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"files": list})
	case strings.HasPrefix(rest, "files/"):
		name := strings.TrimPrefix(rest, "files/")
		raw, _ := io.ReadAll(r.Body)
		switch r.Method {
		case http.MethodPut:
			c.files[name] = string(raw)
		case http.MethodPost:
			c.files[name] += string(raw)
		default:
			body, ok := c.files[name]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Write([]byte(body))
		}
	default:
		http.NotFound(w, r)
	}
}

func TestBotComputer(t *testing.T) {
	f, db := signedInChatFront(t)
	a, ctx := f.API, t.Context()
	const botID = "b0b00000-0000-4000-8000-000000000001"
	seed(t, db, `insert into bot (id, org_id, owner_user_id, name, coat, pattern, thread_id) values ($1, 'org', 'member', 'Mochi', 'ginger', 'solid', $2)`,
		botID, threadMine)
	in := agentCoreInput{OrgID: "org", ThreadID: threadMine, Bot: &botCoreInput{BotID: botID, Actor: runActorRow{UserID: "member"}}}

	if tools := a.botComputerTools(in); len(tools) != 0 {
		t.Fatalf("an install with no computer gave %d computer tools", len(tools))
	}
	res := call(f, http.MethodGet, "/api/v1/my/computer", "", sessionCookie("member"))
	if res.Code != http.StatusOK || decode(t, res)["available"] != false {
		t.Fatalf("no computer: %d %s", res.Code, res.Body)
	}

	fake := &fakeComputer{files: map[string]string{}}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	a.ComputerURL, a.ComputerKey = srv.URL, "computer-key"
	id := computerID("org", "member")
	t.Cleanup(func() { computerHolds.Delete(id) })

	tool := func(name string, pairs ...any) toolResult {
		t.Helper()
		for _, d := range a.botComputerTools(in) {
			if d.name == name {
				res, err := d.call(ctx, jsObjOf(pairs...))
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				return res
			}
		}
		t.Fatalf("no tool %s", name)
		return toolResult{}
	}
	lastAct := func() map[string]any {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return fake.acts[len(fake.acts)-1]
	}

	t.Run("the bot opens a page and reads it", func(t *testing.T) {
		if res := tool("open_page", "url", "file:///etc/passwd"); !res.isError {
			t.Fatalf("a file address passed: %s", res.text)
		}
		res := tool("open_page", "url", "https://portal.supplier.example/login")
		if res.isError || !strings.Contains(res.text, "ref=e1") || !strings.Contains(res.text, "portal.supplier.example") {
			t.Fatalf("open: %+v", res)
		}
		if res := tool("click_element", "ref", "e1"); res.isError || lastAct()["ref"] != "e1" {
			t.Fatalf("click: %+v %v", res, lastAct())
		}
	})

	t.Run("the bot keeps a tracker file", func(t *testing.T) {
		if res := tool("write_file", "path", "../outside.md", "content", "x"); !res.isError {
			t.Fatal("a path outside the workspace passed")
		}
		tool("write_file", "path", "trackers/orders.md", "content", "Asked: check order 7.\n")
		tool("write_file", "path", "trackers/orders.md", "content", "Done: order 7 is late.\n", "add", "end")
		if res := tool("read_file", "path", "trackers/orders.md"); !strings.Contains(res.text, "Asked: check order 7.") || !strings.Contains(res.text, "order 7 is late") {
			t.Fatalf("read: %s", res.text)
		}
		if res := tool("read_file", "path", "trackers/none.md"); !res.isError {
			t.Fatalf("a missing file passed: %s", res.text)
		}
		if res := tool("list_files"); !strings.Contains(res.text, "trackers/orders.md") {
			t.Fatalf("list: %s", res.text)
		}
	})

	t.Run("the server types a saved password and the bot never reads it", func(t *testing.T) {
		item, err := a.vaultSave(ctx, "org", "member", "supplier.example", "amy@shop.example", "s3cret-Pass")
		if err != nil {
			t.Fatal(err)
		}
		if res := tool("list_logins"); !strings.Contains(res.text, item.ID) || strings.Contains(res.text, "s3cret") {
			t.Fatalf("list: %s", res.text)
		}
		res := tool("fill_login", "login_id", item.ID, "name_ref", "e1", "password_ref", "e2")
		if res.isError || strings.Contains(res.text, "s3cret") {
			t.Fatalf("fill: %+v", res)
		}
		if act := lastAct(); act["ref"] != "e2" || act["text"] != "s3cret-Pass" || act["secret"] != true {
			t.Fatalf("the service got %v", act)
		}

		tool("open_page", "url", "https://supplier.example.evil.test/login")
		before := len(fake.acts)
		if res := tool("fill_login", "login_id", item.ID, "password_ref", "e2"); !res.isError || !strings.Contains(res.text, "another site") {
			t.Fatalf("a fill on another site passed: %+v", res)
		}
		for _, act := range fake.acts[before:] {
			if act["text"] == "s3cret-Pass" {
				t.Fatal("the password went to another site")
			}
		}
		tool("open_page", "url", "http://supplier.example/login")
		if res := tool("fill_login", "login_id", item.ID, "password_ref", "e2"); !res.isError {
			t.Fatal("a fill on a page with no TLS passed")
		}
	})

	t.Run("the bot makes a login for a new account", func(t *testing.T) {
		res := tool("make_login", "site", "https://www.newshop.example/signup", "login", "amy@shop.example")
		if res.isError || !strings.Contains(res.text, "newshop.example") {
			t.Fatalf("make: %+v", res)
		}
		secret := rowText(t, db, `select secret from user_vault_item where site = 'newshop.example'`)
		if !strings.HasPrefix(secret, "enc:v1:") || strings.Contains(res.text, "password") {
			t.Fatalf("stored %q, answer %s", secret[:7], res.text)
		}
		if res := tool("make_login", "site", "newshop.example", "login", "AMY@shop.example"); !res.isError {
			t.Fatal("a second login with one name passed")
		}
	})

	t.Run("a person takes over and the bot waits", func(t *testing.T) {
		member := sessionCookie("member")
		if res := call(f, http.MethodPost, "/api/v1/my/computer/input", `{"kind":"key","key":"Return"}`, member); res.Code != http.StatusConflict {
			t.Fatalf("input with no hold: %d", res.Code)
		}
		res := call(f, http.MethodPatch, "/api/v1/my/computer", `{"held":true}`, member)
		if res.Code != http.StatusOK || decode(t, res)["held"] != true {
			t.Fatalf("take over: %d %s", res.Code, res.Body)
		}
		if res := tool("look_at_page"); !res.isError || !strings.Contains(res.text, "holds the computer") {
			t.Fatalf("the bot acted while its person held the computer: %+v", res)
		}
		if res := call(f, http.MethodPost, "/api/v1/my/computer/input", `{"kind":"click","x":0.5,"y":0.25}`, member); res.Code != http.StatusOK || lastAct()["x"] != 0.5 {
			t.Fatalf("click: %d %s %v", res.Code, res.Body, lastAct())
		}
		if res := call(f, http.MethodPost, "/api/v1/my/computer/input", `{"kind":"click","x":2,"y":0}`, member); res.Code != http.StatusBadRequest {
			t.Fatalf("a click outside the screen: %d", res.Code)
		}
		if res := call(f, http.MethodGet, "/api/v1/my/computer/screen", "", member); res.Code != http.StatusOK || res.Body.String() != "jpeg" {
			t.Fatalf("screen: %d", res.Code)
		}
		if res := call(f, http.MethodPatch, "/api/v1/my/computer", `{"held":false}`, member); decode(t, res)["held"] != false {
			t.Fatalf("give back: %s", res.Body)
		}
		if res := tool("look_at_page"); res.isError {
			t.Fatalf("the bot still waits: %s", res.text)
		}
		if res := call(f, http.MethodPatch, "/api/v1/my/computer", `{"awake":false}`, member); decode(t, res)["state"] != "asleep" {
			t.Fatalf("sleep: %s", res.Body)
		}
		if res := call(f, http.MethodGet, "/api/v1/my/computer/screen", "", member); res.Code != http.StatusConflict {
			t.Fatalf("screen of a computer that sleeps: %d", res.Code)
		}
	})

	t.Run("each person has their own computer", func(t *testing.T) {
		if computerID("org", "member") == computerID("org", "admin") {
			t.Fatal("two persons share a computer id")
		}
	})
}
