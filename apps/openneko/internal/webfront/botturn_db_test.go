package webfront

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestBotTurn(t *testing.T) {
	f, db := signedInChatFront(t)
	a := f.API
	a.turnResolve = fixedBackend("http://unused")
	a.slots.setLimit(1)
	const botID = "b0700000-0000-4000-8000-000000000001"
	seed(t, db, `insert into bot (id, org_id, owner_user_id, name, coat, pattern, instructions, thread_id)
		values ($1, 'org', 'member', 'Mochi', 'ginger', 'solid', 'Watch the open orders.', $2)`, botID, threadMine)

	var mu sync.Mutex
	var turns []agentCoreInput
	var toolText string
	plan := func(in agentCoreInput) string { return "" }
	a.turnCore = func(ctx context.Context, in agentCoreInput) (axRunResult, error) {
		mu.Lock()
		turns = append(turns, in)
		task := plan(in)
		mu.Unlock()
		if in.Bot == nil {
			if in.UserMessage == "wait" {
				<-ctx.Done()
				return axRunResult{}, ctx.Err()
			}
			_ = in.Emit(ctx, statusEvent("Reading the orders"))
			_ = in.Emit(ctx, jsObjOf("type", "surface", "messages", []any{jsObjOf("createSurface", jsObjOf("surfaceId", "orders"))},
				"source", []any{`{"title":"Open orders"}`}))
			return axRunResult{Status: "completed", FinalText: "Five orders are open."}, nil
		}
		if task == "" {
			return axRunResult{Status: "completed", FinalText: "Hello. How can I help?"}, nil
		}
		tools := a.botDoorTools(in)
		res, err := tools[0].call(ctx, jsObjOf("task", task))
		if err == nil && strings.Contains(task, "again") {
			res, err = tools[0].call(ctx, jsObjOf("task", " "+task))
		}
		if err != nil {
			return axRunResult{}, err
		}
		if strings.Contains(task, "chart") {
			var out doorTask
			_ = json.Unmarshal([]byte(res.text), &out)
			for _, d := range a.botDoorTools(in) {
				if d.name == "show_task_cards" {
					if shown, err := d.call(ctx, jsObjOf("task_id", out.TaskID)); err != nil || shown.isError {
						return axRunResult{}, fmt.Errorf("show cards: %v %s", err, shown.text)
					}
				}
			}
		}
		mu.Lock()
		toolText = res.text
		mu.Unlock()
		return axRunResult{Status: "completed", FinalText: "You have five open orders."}, nil
	}
	send := func(thread, message string) string {
		t.Helper()
		w := call(f, "POST", "/api/v1/work/threads/"+thread+"/runs", `{"message":"`+message+`"}`, sessionCookie("member"))
		runID, _ := decode(t, w)["runId"].(string)
		if w.Code != 200 || runID == "" {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return runID
	}
	doorThreads := func() string {
		return rowText(t, db, `select count(*)::text from work_thread where org_id = 'org' and channel = 'door'`)
	}

	t.Run("a small request gets an answer with no server run", func(t *testing.T) {
		runID := send(threadMine, "hello")
		if status := waitRun(t, db, runID); status != "completed" {
			t.Fatalf("status %s", status)
		}
		mu.Lock()
		in := turns[len(turns)-1]
		mu.Unlock()
		if in.Bot == nil || in.Bot.BotID != botID || in.Workflow != nil || in.Shell {
			t.Fatalf("not a bot turn: %+v", in.Bot)
		}
		for _, want := range []string{"You are Mochi, the bot of", "Watch the open orders.", "mcp_neko_door_delegate_task", "hello"} {
			if !strings.Contains(in.Prompt, want) {
				t.Errorf("the prompt lacks %q", want)
			}
		}
		if strings.Contains(in.Prompt, "<data_access>") || strings.Contains(in.Prompt, "terminal") {
			t.Error("the prompt holds parts of the server agent's prompt")
		}
		if kind := rowText(t, db, `select kind from work_run where id = $1`, runID); kind != "bot" {
			t.Fatalf("kind %s", kind)
		}
		if got := rowText(t, db, `select content from work_message where run_id = $1 and role = 'assistant'`, runID); got != "Hello. How can I help?" {
			t.Fatalf("answer %q", got)
		}
		if n := doorThreads(); n != "0" {
			t.Fatalf("%s server threads", n)
		}
	})

	t.Run("a file attached in the bot chat reaches the server agent's task", func(t *testing.T) {
		roots, err := orgWorkspace("org")
		if err != nil {
			t.Fatal(err)
		}
		mine := filepath.Join(roots.Uploads, threadMine)
		if err := os.MkdirAll(mine, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(mine, "leads.xlsx"), []byte("workbook"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(mine) })
		if err := os.WriteFile(filepath.Join(mine, "notes.csv"), []byte("a,b"), 0o644); err != nil {
			t.Fatal(err)
		}
		plan = func(in agentCoreInput) string {
			if in.Bot != nil {
				return "Count the leads in uploads/" + threadMine + "/leads.xlsx (leads.xlsx, 1 KB)."
			}
			return ""
		}
		var made string
		core := a.turnCore
		a.turnCore = func(ctx context.Context, in agentCoreInput) (axRunResult, error) {
			if in.Bot == nil {
				made = "runs/" + in.RunID + "/artifacts/report.html"
				_ = in.Emit(ctx, jsObjOf("type", "artifact", "artifact", jsObjOf("path", made, "label", "report.html")))
			}
			return core(ctx, in)
		}
		t.Cleanup(func() { a.turnCore = core })
		runID := send(threadMine, `Count the leads.\n\nI've attached files:\n- uploads/`+threadMine+`/leads.xlsx  (leads.xlsx, 1 KB)\n- uploads/`+threadMine+`/notes.csv  (notes.csv, 1 KB)`)
		if status := waitRun(t, db, runID); status != "completed" {
			t.Fatalf("status %s", status)
		}
		taskID := rowText(t, db, `select id::text from work_thread where channel = 'door' and origin_run_id = $1`, runID)
		t.Cleanup(func() { os.RemoveAll(filepath.Join(roots.Uploads, taskID)) })
		if got, err := os.ReadFile(filepath.Join(roots.Uploads, taskID, "leads.xlsx")); err != nil || string(got) != "workbook" {
			t.Fatalf("the task has no copy of the file: %q %v", got, err)
		}
		want := "Count the leads in uploads/" + taskID + "/leads.xlsx (leads.xlsx, 1 KB).\n\nThe person attached:\n- uploads/" + taskID + "/notes.csv"
		if got := rowText(t, db, `select content from work_message where thread_id = $1 and role = 'user'`, taskID); got != want {
			t.Fatalf("task message %q, want %q", got, want)
		}
		if got := rowText(t, db, `select payload->'artifact'->>'path' from work_run_event where run_id = $1 and kind = 'artifact'`, runID); got != made || made == "" {
			t.Fatalf("the bot chat shows file %q, want %q", got, made)
		}
		mu.Lock()
		text := toolText
		mu.Unlock()
		if !strings.Contains(text, `"files":[{"path":"`+made+`","name":"report.html"}]`) {
			t.Fatalf("the bot got no file list: %s", text)
		}
		tasks, err := a.botTasks(context.Background(), "org", botID, threadMine)
		if err != nil || len(tasks) == 0 || tasks[0].ID != taskID || tasks[0].Status != "completed" {
			t.Fatalf("earlier tasks %+v %v", tasks, err)
		}
		if lines := buildBotPrompt(botPromptInput{Bot: threadBot{Name: "Mochi"}, Tasks: tasks}); !strings.Contains(lines, "- task_id "+taskID+": ") {
			t.Fatalf("the prompt lists no earlier task: %s", lines)
		}
	})

	t.Run("a data request goes to the server agent with one slot", func(t *testing.T) {
		plan = func(in agentCoreInput) string {
			if in.Bot != nil {
				return "Count the open orders."
			}
			return ""
		}
		runID := send(threadMine, "How many orders are open?")
		if status := waitRun(t, db, runID); status != "completed" {
			t.Fatalf("status %s", status)
		}
		mu.Lock()
		text := toolText
		mu.Unlock()
		taskID := rowText(t, db, `select id::text from work_thread where org_id = 'org' and channel = 'door'
			and origin_bot_id = $1 and origin_run_id = $2 and created_by_user_id = 'member'`, botID, runID)
		if taskID == "" || !strings.Contains(text, "Five orders are open.") || !strings.Contains(text, `"task_id":"`+taskID+`"`) {
			t.Fatalf("task %q, tool result %q", taskID, text)
		}
		if got := rowText(t, db, `select r.kind || ' ' || r.actor_user_id || ' ' || r.status from work_run r where r.thread_id = $1`, taskID); got != "agent member completed" {
			t.Fatalf("server run: %s", got)
		}
		if got := rowText(t, db, `select content from work_message where run_id = $1 and role = 'assistant'`, runID); got != "You have five open orders." {
			t.Fatalf("answer %q", got)
		}
		lines := rowText(t, db, `select string_agg(payload->>'message', '|' order by id) from work_run_event
			where run_id = $1 and kind = 'status'`, runID)
		at := strings.Index(lines, "Asked the company agent…")
		if at < 0 || !strings.Contains(lines[at:], "Reading the orders") {
			t.Fatalf("step lines: %s", lines)
		}
		mu.Lock()
		server := turns[len(turns)-1]
		mu.Unlock()
		if server.Bot != nil || server.CardsOff || server.CoreCards {
			t.Fatalf("the task of a bot ran with no rich cards: %+v %+v", server.CardsOff, server.CoreCards)
		}
		if !strings.Contains(text, `"cards":[{"title":"Open orders"}]`) {
			t.Fatalf("the bot got no card: %s", text)
		}
		if got := rowText(t, db, `select count(*)::text from work_run_event where run_id = $1 and kind = 'surface'`, runID); got != "0" {
			t.Fatal("the bot chat shows cards that the bot did not ask to show")
		}
		plan = func(in agentCoreInput) string {
			if in.Bot != nil {
				return "Count the open orders, with a chart."
			}
			return ""
		}
		chartRun := send(threadMine, "Show the open orders as a chart.")
		if status := waitRun(t, db, chartRun); status != "completed" {
			t.Fatalf("status %s", status)
		}
		if got := rowText(t, db, `select payload::text from work_run_event where run_id = $1 and kind = 'surface'`, chartRun); !strings.Contains(got, `"surfaceId": "orders"`) ||
			!strings.Contains(got, `"keep": true`) || strings.Contains(got, "source") {
			t.Fatalf("card in the bot chat: %s", got)
		}
		if got := rowText(t, db, `select count(*)::text from work_message where thread_id = $1 and content = 'Five orders are open.'`, threadMine); got != "0" {
			t.Fatal("the server agent's answer is in the bot chat")
		}
	})

	t.Run("the same task twice in one turn reads the first task", func(t *testing.T) {
		plan = func(in agentCoreInput) string {
			if in.Bot != nil {
				return "Count the open orders again."
			}
			return ""
		}
		runID := send(threadMine, "Count them again.")
		if status := waitRun(t, db, runID); status != "completed" {
			t.Fatalf("status %s", status)
		}
		taskID := rowText(t, db, `select string_agg(id::text, ',') from work_thread where channel = 'door' and origin_run_id = $1`, runID)
		mu.Lock()
		text := toolText
		mu.Unlock()
		if strings.Contains(taskID, ",") || taskID == "" || !strings.Contains(text, `"task_id":"`+taskID+`"`) ||
			rowText(t, db, `select count(*)::text from work_run where thread_id::text = $1`, taskID) != "1" {
			t.Fatalf("tasks %q, result %s", taskID, text)
		}
	})

	t.Run("a chat with no bot starts a server agent run", func(t *testing.T) {
		var plain string
		if err := db.QueryRow(context.Background(), `insert into work_thread (org_id, title, channel, created_by_user_id, backend_state)
			values ('org', 'Plain', 'web', 'member', '{}') returning id::text`).Scan(&plain); err != nil {
			t.Fatal(err)
		}
		runID := send(plain, "How many orders are open?")
		if status := waitRun(t, db, runID); status != "completed" {
			t.Fatalf("status %s", status)
		}
		mu.Lock()
		in := turns[len(turns)-1]
		mu.Unlock()
		if in.Bot != nil || in.RunID != runID {
			t.Fatalf("a bot turn ran in a chat with no bot")
		}
		if kind := rowText(t, db, `select kind from work_run where id = $1`, runID); kind != "agent" {
			t.Fatalf("kind %s", kind)
		}
	})

	t.Run("a stop of the bot turn stops the server run", func(t *testing.T) {
		plan = func(in agentCoreInput) string {
			if in.Bot != nil {
				return "wait"
			}
			return ""
		}
		runID := send(threadMine, "Start a long job")
		var serverRun string
		for i := 0; i < 400 && serverRun == ""; i++ {
			serverRun = rowText(t, db, `select max(r.id::text) from work_run r join work_thread t on t.id = r.thread_id
				where t.origin_run_id = $1 and r.status = 'running'`, runID)
			if serverRun == "" {
				time.Sleep(25 * time.Millisecond)
			}
		}
		if serverRun == "" {
			t.Fatal("no server run started")
		}
		if w := call(f, "POST", "/api/v1/work/runs/"+runID+"/cancel", `{}`, sessionCookie("member")); w.Code != 200 {
			t.Fatalf("cancel: %d %s", w.Code, w.Body)
		}
		if status := waitRun(t, db, runID); status != "cancelled" {
			t.Fatalf("bot turn %s", status)
		}
		if status := waitRun(t, db, serverRun); status == "completed" || status == "running" {
			t.Fatalf("server run %s", status)
		}
	})
}
