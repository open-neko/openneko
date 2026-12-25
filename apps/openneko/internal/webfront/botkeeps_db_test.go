package webfront

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/open-neko/neko/apps/openneko/internal/jobs"
)

func TestBotKeepsNotesAndRoutines(t *testing.T) {
	f, db := signedInChatFront(t)
	a := f.API
	seedRiver(t, db, f)
	a.turnResolve = fixedBackend("http://unused")
	ctx := context.Background()
	const (
		botID    = "b0900000-0000-4000-8000-000000000001"
		workflow = "b0910000-0000-4000-8000-000000000001"
		thread   = "b0920000-0000-4000-8000-000000000001"
		workRun  = "b0930000-0000-4000-8000-000000000001"
		run      = "b0940000-0000-4000-8000-000000000001"
	)
	seed(t, db, `insert into bot (id, org_id, owner_user_id, name, coat, pattern, instructions, thread_id)
		values ($1, 'org', 'member', 'Mochi', 'ginger', 'solid', 'Keep the reorder list short.', $2)`, botID, threadMine)
	seed(t, db, `insert into operator_profile (org_id, user_id, role_template) values ('org', 'member', 'Head of purchasing')`)
	seed(t, db, `insert into work_message (org_id, thread_id, role, content, created_at) values
		('org', $1, 'user', 'The supplier for copper foil is Kestrel Metals in Leeds.', now() - interval '90 days'),
		('org', $1, 'assistant', 'Noted.', now() - interval '90 days')`, threadMine)

	in := agentCoreInput{OrgID: "org", ThreadID: threadMine, RunID: workRun, Bot: &botCoreInput{BotID: botID, Actor: runActorRow{UserID: "member"}}}
	tool := func(name string, pairs ...any) toolResult {
		t.Helper()
		for _, d := range append(a.botMemoryTools(in), a.botRoutineTools(in)...) {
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
	idOf := func(res toolResult, key string) string {
		t.Helper()
		i := strings.Index(res.text, `"`+key+`":"`)
		if res.isError || i < 0 {
			t.Fatalf("no %s in %s", key, res.text)
		}
		return res.text[i+len(key)+4 : i+len(key)+40]
	}

	t.Run("the bot saves, changes, finds and forgets a note", func(t *testing.T) {
		first := idOf(tool("save_memory", "text", "Amit wants the reorder list on Mondays."), "memory_id")
		if again := idOf(tool("save_memory", "text", "amit wants the reorder list on mondays."), "memory_id"); again != first {
			t.Fatalf("the same fact made a second note: %s %s", first, again)
		}
		other := idOf(tool("save_memory", "text", "The time zone of Amit is Europe/Berlin."), "memory_id")
		tool("update_memory", "memory_id", first, "text", "Amit wants the reorder list on Tuesdays.")
		if res := tool("search_memory", "query", "reorder list day"); !strings.Contains(res.text, "Tuesdays") || strings.Contains(res.text, "Berlin") {
			t.Fatalf("search: %s", res.text)
		}
		if res := tool("forget_memory", "memory_id", other); res.isError {
			t.Fatal(res.text)
		}
		if res := tool("forget_memory", "memory_id", other); !res.isError {
			t.Fatal("a second forget of the same note passed")
		}
		notes, err := a.botPromptNotes(ctx, botID, "")
		if err != nil || len(notes) != 1 || notes[0].Text != "Amit wants the reorder list on Tuesdays." {
			t.Fatalf("notes %+v %v", notes, err)
		}
	})

	t.Run("a note beyond the character limit comes back when the message matches it", func(t *testing.T) {
		seed(t, db, `insert into bot_memory (org_id, bot_id, text, updated_at) values ('org', $1, $2, now() - interval '30 days')`,
			botID, "The warehouse in Rotterdam closes at four.")
		for i := 0; i < 7; i++ {
			seed(t, db, `insert into bot_memory (org_id, bot_id, text) values ('org', $1, $2)`, botID, strings.Repeat("filler ", 135)+string(rune('a'+i)))
		}
		plain, err := a.botPromptNotes(ctx, botID, "hello")
		if err != nil {
			t.Fatal(err)
		}
		matched, err := a.botPromptNotes(ctx, botID, "when does the Rotterdam warehouse close?")
		if err != nil {
			t.Fatal(err)
		}
		has := func(list []botNote) bool {
			for _, n := range list {
				if strings.Contains(n.Text, "Rotterdam") {
					return true
				}
			}
			return false
		}
		if has(plain) || !has(matched) {
			t.Fatalf("plain %d notes (old note %v), matched %d notes (old note %v)", len(plain), has(plain), len(matched), has(matched))
		}
		seed(t, db, `delete from bot_memory where text like 'filler %'`)
	})

	t.Run("the bot finds an old message of its chat", func(t *testing.T) {
		res := tool("search_work", "query", "copper foil supplier")
		if !strings.Contains(res.text, "Kestrel Metals") || !strings.Contains(res.text, `"from":"person"`) || !strings.Contains(res.text, `"chat":"Mochi"`) {
			t.Fatalf("chat search: %s", res.text)
		}
		if res := tool("search_work", "query", "zebra"); !strings.Contains(res.text, `"messages":[]`) || !strings.Contains(res.text, `"tasks":[]`) {
			t.Fatalf("a search with no hit: %s", res.text)
		}
	})

	var routine string
	t.Run("a routine needs a real schedule", func(t *testing.T) {
		for _, bad := range [][2]string{{"* * * * *", "UTC"}, {"0 7 * *", "UTC"}, {"0 7 * * *", "Mars/Olympus"}} {
			if res := tool("add_routine", "cron", bad[0], "timezone", bad[1], "instruction", "Send the stock list."); !res.isError {
				t.Fatalf("%v passed: %s", bad, res.text)
			}
		}
		routine = idOf(tool("add_routine", "cron", "0  7 * * 1-5", "timezone", "Europe/Berlin", "instruction", "Send me the stock list."), "routine_id")
		if got := rowText(t, db, `select cron || '|' || timezone || '|' || enabled || '|' || (next_fire_at > now()) from bot_routine where id = $1`, routine); got != "0 7 * * 1-5|Europe/Berlin|true|true" {
			t.Fatalf("routine row %s", got)
		}
		if res := tool("change_routine", "routine_id", routine, "state", "paused"); !strings.Contains(res.text, `"state":"paused"`) {
			t.Fatal(res.text)
		}
		tool("change_routine", "routine_id", routine, "state", "active", "instruction", "Send me the stock list of the Leeds warehouse.")
	})

	var mu sync.Mutex
	var turns []agentCoreInput
	a.turnCore = func(ctx context.Context, in agentCoreInput) (axRunResult, error) {
		mu.Lock()
		turns = append(turns, in)
		mu.Unlock()
		return axRunResult{Status: "completed", FinalText: "The Leeds warehouse holds 40 rolls."}, nil
	}

	t.Run("a routine whose time came wakes the bot once", func(t *testing.T) {
		now := time.Now().UTC()
		if n, err := a.fireDueBotRoutines(ctx, now); err != nil || n != 0 {
			t.Fatalf("fired before the time: %d %v", n, err)
		}
		seed(t, db, `update bot_routine set next_fire_at = $2 where id = $1`, routine, now.Add(-3*time.Hour))
		if n, err := a.fireDueBotRoutines(ctx, now); err != nil || n != 1 {
			t.Fatalf("fired %d %v", n, err)
		}
		if n, err := a.fireDueBotRoutines(ctx, now); err != nil || n != 0 {
			t.Fatalf("fired again: %d %v", n, err)
		}
		queued := riverQueueJobs(t, db, "bot_wake", "work_run")
		if len(queued) != 1 || !strings.Contains(queued[0].Args, routine) {
			t.Fatalf("wake jobs: %+v", queued)
		}
		wake := jobs.BotWakeArgs{OrgID: "org", BotID: botID, RoutineID: routine, FireAt: jsTime(now.Add(-3 * time.Hour))}
		if err := a.BotWake(ctx, wake); err != nil {
			t.Fatal(err)
		}
		if err := a.BotWake(ctx, wake); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(turns) != 1 {
			t.Fatalf("turns = %d", len(turns))
		}
		got := turns[0]
		if got.Bot == nil || !got.Bot.Wake {
			t.Fatalf("not a wake turn: %+v", got.Bot)
		}
		for _, want := range []string{"<routine>\nSend me the stock list of the Leeds warehouse.\n</routine>", "Keep the reorder list short.",
			"gave this as their job title: Head of purchasing", "<memory>", "Amit wants the reorder list on Tuesdays.",
			"<routines>", "0 7 * * 1-5 (Europe/Berlin): Send me the stock list of the Leeds warehouse."} {
			if !strings.Contains(got.Prompt, want) {
				t.Errorf("the prompt lacks %q", want)
			}
		}
		if got := rowText(t, db, `select m.content from work_run r join work_message m on m.run_id = r.id and m.role = 'assistant'
			where r.thread_id = $1 and r.client_request_id like 'routine-%'`, threadMine); got != "The Leeds warehouse holds 40 rolls." {
			t.Fatalf("routine message: %s", got)
		}
	})

	t.Run("a paused routine does not fire", func(t *testing.T) {
		tool("change_routine", "routine_id", routine, "state", "paused")
		seed(t, db, `update bot_routine set next_fire_at = now() - interval '1 hour' where id = $1`, routine)
		if n, err := a.fireDueBotRoutines(ctx, time.Now().UTC()); err != nil || n != 0 {
			t.Fatalf("fired %d %v", n, err)
		}
	})

	t.Run("a watched run that fails with no output wakes the bot", func(t *testing.T) {
		seed(t, db, `insert into workflow_definition (id, org_id, name, owner_user_id) values ($1, 'org', 'Late orders', 'member')`, workflow)
		seed(t, db, `insert into work_thread (id, org_id) values ($1, 'org')`, thread)
		seed(t, db, `insert into work_run (id, org_id, thread_id, backend, status) values ($1, 'org', $2, 'test', 'running')`, workRun, thread)
		seed(t, db, `insert into workflow_run (id, org_id, workflow_id, thread_id, work_run_id, trigger_kind, status)
			values ($1, 'org', $2, $3, $4, 'cron', 'running')`, run, workflow, thread, workRun)
		seed(t, db, `insert into subscription (org_id, bot_id, source_kind, filter) values ('org', $1, 'workflow_output', jsonb_build_object('workflow_id', $2::text))`, botID, workflow)
		before := len(riverQueueJobs(t, db, "bot_wake", "work_run"))
		cause := "The orders table did not answer."
		if err := a.finishWorkflowRun(ctx, run, "failed", nil, &cause); err != nil {
			t.Fatal(err)
		}
		queued := riverQueueJobs(t, db, "bot_wake", "work_run")
		if len(queued) != before+1 || !strings.Contains(queued[len(queued)-1].Args, run) {
			t.Fatalf("wake jobs: %+v", queued)
		}
		event, err := a.botRunEvent(ctx, "org", run)
		if err != nil || !strings.Contains(event, "Workflow: Late orders") || !strings.Contains(event, "Run state: failed") || !strings.Contains(event, cause) {
			t.Fatalf("event %q %v", event, err)
		}
	})

	t.Run("a one-time routine fires once and is then removed", func(t *testing.T) {
		now := time.Now().UTC()
		var once string
		if err := db.QueryRow(ctx, `insert into bot_routine (org_id, bot_id, cron, timezone, instruction, next_fire_at, once)
			values ('org', $1::uuid, '26 17 15 12 *', 'UTC', 'Say the stock of Leeds.', $2, true) returning id::text`,
			botID, now.Add(-time.Minute)).Scan(&once); err != nil {
			t.Fatal(err)
		}
		if n, err := a.fireDueBotRoutines(ctx, now); err != nil || n != 1 {
			t.Fatalf("fired %d %v", n, err)
		}
		if got := rowText(t, db, `select (next_fire_at is null)::text from bot_routine where id = $1`, once); got != "true" {
			t.Fatalf("next time of a one-time routine: %s", got)
		}
		if err := a.BotWake(ctx, jobs.BotWakeArgs{OrgID: "org", BotID: botID, RoutineID: once, FireAt: jsTime(now)}); err != nil {
			t.Fatal(err)
		}
		if got := rowText(t, db, `select count(*)::text from bot_routine where id = $1`, once); got != "0" {
			t.Fatalf("one-time routine rows after its run: %s", got)
		}
	})
}
