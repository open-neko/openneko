package webfront

import (
	"context"
	"slices"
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
	a.turnCore = func(ctx context.Context, in agentCoreInput) (axRunResult, error) {
		mu.Lock()
		turns = append(turns, in)
		mu.Unlock()
		if in.UserMessage == "wait" {
			<-ctx.Done()
			return axRunResult{}, ctx.Err()
		}
		return axRunResult{Status: "completed", FinalText: "Five orders are open."}, nil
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
	last := func() agentCoreInput {
		mu.Lock()
		defer mu.Unlock()
		return turns[len(turns)-1]
	}

	t.Run("a bot answers a data request in its own run", func(t *testing.T) {
		runID := send(threadMine, "How many orders are open?")
		if status := waitRun(t, db, runID); status != "completed" {
			t.Fatalf("status %s", status)
		}
		in := last()
		if in.Bot == nil || in.Bot.BotID != botID || in.Workflow != nil || in.RunID != runID {
			t.Fatalf("not the bot's own turn: %+v", in.Bot)
		}
		for _, want := range []string{"You are Mochi, the bot of", "Watch the open orders.", "<your_work>", "<data_access>",
			"mcp_neko_bot_save_memory", "mcp_neko_bot_react_message", "How many orders are open?"} {
			if !strings.Contains(in.Prompt, want) {
				t.Errorf("the prompt lacks %q", want)
			}
		}
		for _, gone := range []string{"mcp_neko_door_delegate_task", "mcp_neko_door_continue_task", "You are OpenNeko, running on"} {
			if strings.Contains(in.Prompt, gone) {
				t.Errorf("the prompt holds %q", gone)
			}
		}
		if kind := rowText(t, db, `select kind from work_run where id = $1`, runID); kind != "bot" {
			t.Fatalf("kind %s", kind)
		}
		if got := rowText(t, db, `select content from work_message where run_id = $1 and role = 'assistant'`, runID); got != "Five orders are open." {
			t.Fatalf("answer %q", got)
		}
		if n := rowText(t, db, `select count(*)::text from work_thread where org_id = 'org' and channel = 'door'`); n != "0" {
			t.Fatalf("the bot started %s tasks for another agent", n)
		}
	})

	t.Run("a bot turn has the bot tools and no tool that hands the work over", func(t *testing.T) {
		in := last()
		var names []string
		for _, d := range a.botTools(in) {
			names = append(names, d.server+"."+d.name)
		}
		for _, want := range []string{"neko_door.get_task_result", "neko_door.show_task_cards", "neko_bot.save_memory", "neko_bot.react_message",
			"neko_bot.add_routine", "neko_bot.set_goal", "neko_bot.search_work"} {
			if !slices.Contains(names, want) {
				t.Errorf("the bot lacks %s: %v", want, names)
			}
		}
		for _, gone := range []string{"neko_door.delegate_task", "neko_door.continue_task"} {
			if slices.Contains(names, gone) {
				t.Errorf("the bot has %s", gone)
			}
		}
		server, err := turnTools(turnBinding{BotTools: a.botTools(in)}, nil, []string{"neko_door", "neko_bot"})
		if err != nil || len(server.groups[0].static) != 2 || len(server.groups[0].static)+len(server.groups[1].static) != len(names) {
			t.Fatalf("the tool server splits the bot tools wrong: %v", err)
		}
	})

	t.Run("the prompt lists an earlier task", func(t *testing.T) {
		head := botHead(botPromptInput{Bot: threadBot{Name: "Mochi"}, Tasks: []botTask{{ID: "t-1", Title: "Late orders", Status: "completed", Day: "today"}}})
		if !strings.Contains(head, "- task_id t-1: Late orders (completed, today)") || !strings.Contains(head, "mcp_neko_door_get_task_result") {
			t.Fatalf("the prompt lists no earlier task: %s", head)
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
		in := last()
		if in.Bot != nil || in.RunID != runID || !strings.Contains(in.Prompt, "You are OpenNeko, running on") {
			t.Fatalf("a bot turn ran in a chat with no bot")
		}
		if kind := rowText(t, db, `select kind from work_run where id = $1`, runID); kind != "agent" {
			t.Fatalf("kind %s", kind)
		}
	})

	t.Run("a stop of the bot turn stops its run", func(t *testing.T) {
		runID := send(threadMine, "wait")
		for i := 0; i < 400; i++ {
			mu.Lock()
			started := turns[len(turns)-1].RunID == runID
			mu.Unlock()
			if started {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		if w := call(f, "POST", "/api/v1/work/runs/"+runID+"/cancel", `{}`, sessionCookie("member")); w.Code != 200 {
			t.Fatalf("cancel: %d %s", w.Code, w.Body)
		}
		if status := waitRun(t, db, runID); status != "cancelled" {
			t.Fatalf("bot turn %s", status)
		}
	})
}
