package webfront

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestBotFiles(t *testing.T) {
	f, db := filesFront(t)
	const botID, botOther = "b0b00000-0000-4000-8000-000000000001", "b0b00000-0000-4000-8000-000000000002"
	const taskThread, taskRun = "b0000000-0000-4000-8000-000000000011", "b1000000-0000-4000-8000-000000000011"
	const otherRun = "b1000000-0000-4000-8000-000000000012"
	seed(t, db, `insert into bot (id, org_id, owner_user_id, name, coat, pattern, thread_id) values
		($1, 'org', 'member', 'Mochi', 'ginger', 'solid', $2), ($3, 'org', 'admin', 'Other', 'snow', 'solid', $4)`,
		botID, threadMine, botOther, threadOther)
	seed(t, db, `insert into work_thread (id, org_id, created_by_user_id, origin_bot_id) values ($1, 'org', 'member', $2)`, taskThread, botID)
	seed(t, db, `insert into work_run (id, org_id, thread_id, backend, actor_user_id, actor_role) values
		($1, 'org', $2, 'test', 'member', 'member'), ($3, 'org', $4, 'test', 'admin', 'admin')`, taskRun, taskThread, otherRun, threadOther)
	roots, err := orgWorkspace("org")
	if err != nil {
		t.Fatal(err)
	}

	artifacts := filepath.Join(roots.Runs, runMine, "artifacts")
	for _, want := range []string{"order-7-is-paid.jpg", "order-7-is-paid-2.jpg"} {
		if got, err := saveRunPicture(artifacts, "Order 7 is paid!", []byte("jpeg")); err != nil || got != want {
			t.Fatalf("picture: %q %v, want %q", got, err, want)
		}
	}
	if got, _ := saveRunPicture(artifacts, "…", []byte("jpeg")); got != "screenshot.jpg" {
		t.Fatalf("a name with no letter: %q", got)
	}
	writeTree(t, roots.Runs, map[string]string{taskRun + "/artifacts/report.xlsx": "workbook", otherRun + "/artifacts/theirs.csv": "x"})
	writeTree(t, roots.Uploads, map[string]string{threadMine + "/notes.md": "notes", threadOther + "/private.md": "private"})
	event := func(thread, run, path string) {
		payload, _ := json.Marshal(map[string]any{"type": "artifact", "artifact": map[string]any{"path": path}})
		seed(t, db, `insert into work_run_event (org_id, thread_id, run_id, kind, payload) values ('org', $1, $2, 'artifact', $3)`, thread, run, string(payload))
	}
	event(threadMine, runMine, "runs/"+runMine+"/artifacts/order-7-is-paid.jpg")
	event(threadMine, runMine, "runs/"+runMine+"/artifacts/gone.csv")
	event(taskThread, taskRun, "runs/"+taskRun+"/artifacts/report.xlsx")
	event(threadOther, otherRun, "runs/"+otherRun+"/artifacts/theirs.csv")

	member := sessionCookie("member")
	w := call(f, "GET", "/api/v1/bots/"+botID+"/files", "", member)
	var out struct {
		Files []botFile `json:"files"`
		More  bool      `json:"more"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 200 {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	got := map[string]string{}
	for _, file := range out.Files {
		got[file.Name] = file.Kind + " " + file.From
		if res := call(f, "GET", file.Href, "", member); res.Code != 200 {
			t.Errorf("%s: %d", file.Href, res.Code)
		}
	}
	want := map[string]string{"order-7-is-paid.jpg": "media bot", "report.xlsx": "file bot", "notes.md": "file you"}
	if len(got) != len(want) || out.More {
		t.Fatalf("files: %v", got)
	}
	for name, kind := range want {
		if got[name] != kind {
			t.Errorf("%s: %q, want %q", name, got[name], kind)
		}
	}

	for path, who := range map[string]map[string]string{
		"/api/v1/bots/" + botOther + "/files":                       member,
		"/api/v1/work/files/uploads/" + threadOther + "/private.md": member,
		"/api/v1/work/files/uploads/" + threadMine + "/missing.md":  member,
		"/api/v1/work/files/uploads/" + threadMine + "/%2E%2E":      member,
		"/api/v1/work/files/uploads/" + threadMine + "/notes.md":    sessionCookie("admin"),
	} {
		if res := call(f, "GET", path, "", who); res.Code != 404 {
			t.Errorf("%s: %d", path, res.Code)
		}
	}
	if err := os.Symlink(filepath.Join(roots.Uploads, threadOther, "private.md"), filepath.Join(roots.Uploads, threadMine, "link.md")); err != nil {
		t.Fatal(err)
	}
	if res := call(f, "GET", "/api/v1/work/files/uploads/"+threadMine+"/link.md", "", member); res.Code != 404 {
		t.Errorf("a link in the uploads folder: %d", res.Code)
	}
	if w := call(f, "GET", "/api/v1/bots/"+botID+"/files", "", member); strings.Contains(w.Body.String(), "link.md") {
		t.Errorf("the list holds a link: %s", w.Body)
	}
}

func TestBotComputerFiles(t *testing.T) {
	f, db := filesFront(t)
	a := f.API
	const botID, botOther = "b0b00000-0000-4000-8000-000000000001", "b0b00000-0000-4000-8000-000000000002"
	seed(t, db, `insert into bot (id, org_id, owner_user_id, name, coat, pattern, thread_id) values
		($1, 'org', 'member', 'Mochi', 'ginger', 'solid', $3), ($2, 'org', 'member', 'Kumo', 'snow', 'solid', null)`, botID, botOther, threadMine)
	fake := &fakeComputer{files: map[string]string{}}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	a.ComputerURL, a.ComputerKey = srv.URL, "computer-key"
	bot := &botCoreInput{BotID: botID, Actor: runActorRow{UserID: "member"}}
	in := agentCoreInput{OrgID: "org", ThreadID: threadMine, Bot: bot}
	tool := func(name string, pairs ...any) toolResult {
		t.Helper()
		for _, d := range a.botComputerTools(in) {
			if d.name == name {
				res, err := d.call(t.Context(), jsObjOf(pairs...))
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				return res
			}
		}
		t.Fatalf("no tool %s", name)
		return toolResult{}
	}

	if res := tool("write_file", "path", "/trackers/orders.md", "content", "Asked: order 7."); res.isError {
		t.Fatalf("write: %s", res.text)
	}
	if bot.browsed.Load() {
		t.Fatal("a file write counted as use of the browser")
	}
	tool("open_page", "url", "https://portal.supplier.example/invoices")
	if !bot.browsed.Load() {
		t.Fatal("a page open did not count as use of the browser")
	}
	started := time.Now().Add(-time.Minute)
	fake.mu.Lock()
	fake.files["downloads/invoice-7.pdf"] = "pdf"
	fake.files["downloads/old.pdf"] = "old"
	fake.files["notes-of-kumo.md"] = "kumo"
	fake.changed = map[string]time.Time{"downloads/old.pdf": started.Add(-time.Hour)}
	fake.mu.Unlock()
	a.recordBotDownloads(t.Context(), "org", bot, started)

	member := sessionCookie("member")
	w := call(f, "GET", "/api/v1/bots/"+botID+"/files", "", member)
	var out struct {
		Files []botFile `json:"files"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 200 {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	names := []string{}
	for _, file := range out.Files {
		names = append(names, file.Name)
		res := call(f, "GET", file.Href, "", member)
		if res.Code != 200 || res.Body.String() != map[string]string{"orders.md": "Asked: order 7.", "invoice-7.pdf": "pdf"}[file.Name] {
			t.Errorf("%s: %d %q", file.Href, res.Code, res.Body)
		}
	}
	slices.Sort(names)
	if strings.Join(names, ",") != "invoice-7.pdf,orders.md" {
		t.Fatalf("files of the bot: %v", names)
	}
	for _, path := range []string{
		"/api/v1/bots/" + botOther + "/computer-files/trackers/orders.md",
		"/api/v1/bots/" + botID + "/computer-files/notes-of-kumo.md",
		"/api/v1/bots/" + botID + "/computer-files/downloads/old.pdf",
		"/api/v1/bots/" + botID + "/computer-files/%2E%2E/x",
	} {
		if res := call(f, "GET", path, "", member); res.Code != 404 {
			t.Errorf("%s: %d", path, res.Code)
		}
	}
	if res := call(f, "GET", "/api/v1/bots/"+botID+"/computer-files/trackers/orders.md", "", sessionCookie("admin")); res.Code != 404 {
		t.Errorf("another person: %d", res.Code)
	}

	fake.mu.Lock()
	delete(fake.files, "trackers/orders.md")
	fake.mu.Unlock()
	if w := call(f, "GET", "/api/v1/bots/"+botID+"/files", "", member); strings.Contains(w.Body.String(), "orders.md") {
		t.Errorf("a removed file is still listed: %s", w.Body)
	}
	srv.Close()
	if w := call(f, "GET", "/api/v1/bots/"+botID+"/files", "", member); w.Code != 200 {
		t.Errorf("a computer that does not answer: %d %s", w.Code, w.Body)
	}
}

func TestLibrariesOfBotsAndGroups(t *testing.T) {
	f, db := filesFront(t)
	const mochi, neko = "b0b00000-0000-4000-8000-000000000001", "b0b00000-0000-4000-8000-000000000002"
	const nekoChat, group, task = "b0000000-0000-4000-8000-000000000021", "b0000000-0000-4000-8000-000000000022", "b0000000-0000-4000-8000-000000000023"
	const groupRun, taskRun = "b1000000-0000-4000-8000-000000000022", "b1000000-0000-4000-8000-000000000023"
	seed(t, db, `insert into work_thread (id, org_id, created_by_user_id, channel) values ($1, 'org', 'member', 'web'), ($2, 'org', 'member', 'group')`, nekoChat, group)
	seed(t, db, `insert into bot (id, org_id, owner_user_id, name, coat, pattern, thread_id) values
		($1, 'org', 'member', 'Mochi', 'ginger', 'solid', $3), ($2, 'org', 'member', 'Neko', 'snow', 'solid', $4)`, mochi, neko, threadMine, nekoChat)
	seed(t, db, `insert into chat_member (thread_id, bot_id) values ($1, $2), ($1, $3)`, group, mochi, neko)
	seed(t, db, `insert into work_run (id, org_id, thread_id, backend, actor_user_id, actor_role, kind, bot_id) values
		($1, 'org', $2, 'test', 'member', 'member', 'bot', $3)`, groupRun, group, neko)
	seed(t, db, `insert into work_thread (id, org_id, created_by_user_id, origin_bot_id, origin_run_id) values ($1, 'org', 'member', $2, $3)`, task, neko, groupRun)
	seed(t, db, `insert into work_run (id, org_id, thread_id, backend, actor_user_id, actor_role) values ($1, 'org', $2, 'test', 'member', 'member')`, taskRun, task)
	roots, err := orgWorkspace("org")
	if err != nil {
		t.Fatal(err)
	}
	writeTree(t, roots.Runs, map[string]string{
		runMine + "/artifacts/mochi-page.jpg": "a", groupRun + "/artifacts/neko-page.jpg": "b", taskRun + "/artifacts/orders.xlsx": "c"})
	writeTree(t, roots.Uploads, map[string]string{threadMine + "/for-mochi.md": "d", group + "/for-the-group.png": "e"})
	for _, e := range [][3]string{{threadMine, runMine, "mochi-page.jpg"}, {group, groupRun, "neko-page.jpg"}, {task, taskRun, "orders.xlsx"}} {
		payload, _ := json.Marshal(map[string]any{"type": "artifact", "artifact": map[string]any{"path": "runs/" + e[1] + "/artifacts/" + e[2]}})
		seed(t, db, `insert into work_run_event (org_id, thread_id, run_id, kind, payload) values ('org', $1, $2, 'artifact', $3)`, e[0], e[1], string(payload))
	}

	member := sessionCookie("member")
	names := func(path string) string {
		t.Helper()
		w := call(f, "GET", path, "", member)
		var out struct {
			Files []botFile `json:"files"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 200 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		list := []string{}
		for _, file := range out.Files {
			list = append(list, file.Name)
		}
		slices.Sort(list)
		return strings.Join(list, ",")
	}
	for path, want := range map[string]string{
		"/api/v1/bots/" + mochi + "/files":        "for-mochi.md,mochi-page.jpg",
		"/api/v1/bots/" + neko + "/files":         "neko-page.jpg,orders.xlsx",
		"/api/v1/group-chats/" + group + "/files": "for-the-group.png,neko-page.jpg,orders.xlsx",
	} {
		if got := names(path); got != want {
			t.Errorf("%s: %s, want %s", path, got, want)
		}
	}
	if w := call(f, "GET", "/api/v1/group-chats/"+group+"/files", "", sessionCookie("admin")); w.Code != 404 {
		t.Errorf("another person: %d", w.Code)
	}
	if w := call(f, "GET", "/api/v1/group-chats/"+group+"/files", "", nil); w.Code == 200 {
		t.Errorf("no sign-in: %d", w.Code)
	}
}
