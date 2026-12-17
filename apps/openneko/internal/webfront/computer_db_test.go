package webfront

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeComputer answers as the computer service does and records each act.
type fakeComputer struct {
	mu    sync.Mutex
	acts  []map[string]any
	url   string
	files map[string]string
	// changed holds the time of change of a file; a file with none changed now.
	changed map[string]time.Time
	awake   bool
	text    string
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
		_ = json.NewEncoder(w).Encode(map[string]string{"url": c.url, "title": "Sign in", "text": c.text, "elements": "textbox \"Email\" [ref=e1]\ntextbox \"Password\" [ref=e2]"})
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
	case rest == "screen/stream":
		w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary=frame")
		w.Write([]byte("--frame\r\nContent-Type: image/jpeg\r\nContent-Length: 4\r\n\r\njpeg\r\n"))
	case rest == "screen":
		if !c.awake {
			http.Error(w, `{"error":"the computer sleeps"}`, http.StatusConflict)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Write([]byte("jpeg"))
	case rest == "files":
		list := []map[string]any{}
		for name, body := range c.files {
			at, ok := c.changed[name]
			if !ok {
				at = time.Now()
			}
			list = append(list, map[string]any{"path": name, "bytes": len(body), "changed": at.UTC().Format(time.RFC3339)})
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

	t.Run("the bot saves a picture of the screen into its run", func(t *testing.T) {
		in.Workspace.ArtifactRoot = filepath.Join(t.TempDir(), "artifacts")
		res := tool("save_screenshot", "name", "Order 7 page")
		raw, err := os.ReadFile(filepath.Join(in.Workspace.ArtifactRoot, "order-7-page.jpg"))
		if res.isError || !strings.Contains(res.text, "order-7-page.jpg") || err != nil || string(raw) != "jpeg" {
			t.Fatalf("screenshot: %+v %v %q", res, err, raw)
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

	t.Run("the bot asks for a login and for another secret with a form in the chat", func(t *testing.T) {
		if res := tool("request_login", "site", "portal.example"); !res.isError {
			t.Fatal("a turn with no chat showed a form")
		}
		var shown []*jsObj
		in.Emit = func(_ context.Context, event any) error {
			shown = append(shown, event.(*jsObj))
			return nil
		}
		defer func() { in.Emit = nil }()
		res := tool("request_login", "site", "https://www.portal.example/sign-in", "login", "amy")
		if res.isError || len(shown) != 1 || shown[0].vals["type"] != "secret_request" || shown[0].vals["kind"] != "login" ||
			shown[0].vals["site"] != "portal.example" || shown[0].vals["name"] != "amy" || shown[0].vals["user_id"] != "member" {
			t.Fatalf("login form: %+v %v", res, shown)
		}
		if res := tool("request_login", "site", " "); !res.isError {
			t.Fatal("a form with no site passed")
		}
		res = tool("request_secret", "site", "pay.example", "name", "Company card", "secret_fields", "Card number, CVC", "plain_fields", "Expiry")
		fields := jsStringify(shown[len(shown)-1].vals["fields"], false)
		if res.isError || len(shown) != 2 || shown[1].vals["kind"] != "secret" || shown[1].vals["name"] != "Company card" ||
			fields != `[{"name":"expiry","label":"Expiry","secret":false},{"name":"card_number","label":"Card number","secret":true},{"name":"cvc","label":"CVC","secret":true}]` {
			t.Fatalf("secret form: %+v %s", res, fields)
		}
		if res := tool("request_secret", "site", "pay.example", "name", "Card", "secret_fields", " , "); !res.isError {
			t.Fatal("a form with no field passed")
		}
	})

	t.Run("the server types a field of a saved secret on its site only", func(t *testing.T) {
		res := call(f, http.MethodPost, "/api/v1/my/vault", `{"site":"pay.example","name":"Company card","fields":[
			{"label":"Expiry","secret":false,"value":"12/29"},{"label":"Card number","secret":true,"value":"4111-0000"}]}`, sessionCookie("member"))
		if res.Code != http.StatusOK || strings.Contains(res.Body.String(), "4111") || strings.Contains(res.Body.String(), "12/29") {
			t.Fatalf("save: %d %s", res.Code, res.Body)
		}
		id := decode(t, res)["item"].(map[string]any)["id"].(string)
		if sealed := rowText(t, db, `select secret from user_vault_item where id = $1::uuid`, id); !strings.HasPrefix(sealed, "enc:v1:") {
			t.Fatalf("stored %q", sealed[:7])
		}
		if list := tool("list_logins"); !strings.Contains(list.text, `"fields":["expiry","card_number"]`) || strings.Contains(list.text, "4111") {
			t.Fatalf("list: %s", list.text)
		}
		tool("open_page", "url", "https://evil.example/pay")
		if res := tool("fill_secret", "login_id", id, "field", "card_number", "ref", "e1"); !res.isError {
			t.Fatal("a fill on another site passed")
		}
		tool("open_page", "url", "https://shop.pay.example/checkout")
		if res := tool("fill_secret", "login_id", id, "field", "pin", "ref", "e1"); !res.isError {
			t.Fatal("a fill of a field that the secret lacks passed")
		}
		out := tool("fill_secret", "login_id", id, "field", "card_number", "ref", "e1")
		if out.isError || strings.Contains(out.text, "4111") {
			t.Fatalf("fill: %+v", out)
		}
		fake.mu.Lock()
		typed := fake.acts[len(fake.acts)-1]
		fake.mu.Unlock()
		if typed["text"] != "4111-0000" || typed["secret"] != true {
			t.Fatalf("typed %v", typed)
		}
	})

	t.Run("a long page comes in parts and keeps its elements", func(t *testing.T) {
		fake.mu.Lock()
		fake.text = strings.Repeat("a", 9000) + strings.Repeat("b", 500)
		fake.mu.Unlock()
		res := tool("look_at_page")
		if res.isError || !strings.Contains(res.text, "part 1 of 2") || !strings.Contains(res.text, "[ref=e2]") || strings.Contains(res.text, "bbb") {
			t.Fatalf("part 1: %s", res.text[len(res.text)-300:])
		}
		res = tool("look_at_page", "part", "2")
		if res.isError || !strings.Contains(res.text, "bbb") || !strings.Contains(res.text, "part 2 of 2") || !strings.Contains(res.text, "[ref=e1]") {
			t.Fatalf("part 2: %s", res.text)
		}
		fake.mu.Lock()
		fake.text = ""
		fake.mu.Unlock()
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
		res = call(f, http.MethodGet, "/api/v1/my/computer/screen/stream", "", member)
		if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "jpeg") || !strings.HasPrefix(res.Header().Get("Content-Type"), "multipart/x-mixed-replace") {
			t.Fatalf("screen stream: %d %q", res.Code, res.Header().Get("Content-Type"))
		}
		seed(t, db, `update user_computer_hold set held_until = now() - interval '1 second'`)
		if res := call(f, http.MethodPost, "/api/v1/my/computer/input", `{"kind":"key","key":"Return"}`, member); res.Code != http.StatusConflict {
			t.Fatalf("input after the hold ended: %d", res.Code)
		}
		if res := tool("look_at_page"); res.isError {
			t.Fatalf("the bot waits after the hold ended: %s", res.text)
		}
		call(f, http.MethodPatch, "/api/v1/my/computer", `{"held":true}`, member)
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

	t.Run("a token of the person's app acts as the person; a door token does not", func(t *testing.T) {
		token := func(kind, mark string) map[string]string {
			tok := "onk_dev_" + strings.Repeat(mark, 12) + "_" + strings.Repeat("A", 43)
			sum := sha256.Sum256([]byte(tok))
			seed(t, db, `insert into app_device (org_id, user_id, name, token_prefix, token_verifier, kind) values ('org', 'member', $1, $2, $3, $1)`,
				kind, "onk_dev_"+strings.Repeat(mark, 12), hex.EncodeToString(sum[:]))
			return map[string]string{"Authorization": "Bearer " + tok}
		}
		app, door := token("app", "a"), token("door", "d")
		for _, path := range []string{"/api/v1/my/computer", "/api/v1/my/vault"} {
			if res := call(f, http.MethodGet, path, "", app); res.Code != http.StatusOK {
				t.Fatalf("app token on %s: %d %s", path, res.Code, res.Body)
			}
			if res := call(f, http.MethodGet, path, "", door); res.Code != http.StatusForbidden {
				t.Fatalf("door token on %s: %d", path, res.Code)
			}
		}
		if res := call(f, http.MethodGet, "/api/v1/my/door-tokens", "", app); res.Code != http.StatusForbidden {
			t.Fatalf("an app token read the tokens: %d", res.Code)
		}
	})

	t.Run("each person has their own computer", func(t *testing.T) {
		if computerID("org", "member") == computerID("org", "admin") {
			t.Fatal("two persons share a computer id")
		}
	})
}
