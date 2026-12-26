package webfront

import (
	"context"
	"strings"
	"sync"
	"testing"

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
		for _, d := range a.botMemoryTools(in) {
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
		res := tool("search_chat", "query", "copper foil supplier")
		if !strings.Contains(res.text, "Kestrel Metals") || !strings.Contains(res.text, `"from":"person"`) || !strings.Contains(res.text, `"chat":"Mochi"`) {
			t.Fatalf("chat search: %s", res.text)
		}
		if res := tool("search_chat", "query", "zebra"); !strings.Contains(res.text, `"messages":[]`) || !strings.Contains(res.text, `"tasks":[]`) {
			t.Fatalf("a search with no hit: %s", res.text)
		}
	})

	save := func(pairs ...any) (*jsObj, error) {
		binding := turnBinding{OrgID: "org", ThreadID: threadMine}
		args := jsObjOf(append([]any{"steps", []any{jsObjOf("id", "s1", "description", "Send me the stock list of the Leeds warehouse.")}}, pairs...)...)
		for _, tool := range workflowBuilderTools(binding, a.runTools(binding)) {
			if tool.name == "create_workflow" {
				_, err := tool.call(ctx, args)
				return nil, err
			}
		}
		t.Fatal("no create_workflow tool")
		return nil, nil
	}
	held := func(name string) string {
		return rowText(t, db, `select coalesce(bot_id::text, 'none') || '|' || report || '|' || enabled || '|' || once
			from workflow_definition where org_id = 'org' and owner_user_id = 'member' and name = $1`, name)
	}
	var routine string
	t.Run("a routine that a bot chat saves belongs to the bot", func(t *testing.T) {
		if _, err := save("name", "Each minute", "triggers", jsObjOf("cron", "* * * * *")); err == nil {
			t.Fatal("a routine that wakes the bot each minute passed")
		}
		if _, err := save("name", "Stock list", "triggers", jsObjOf("cron", "0 7 * * 1-5", "timezone", "Europe/Berlin")); err != nil {
			t.Fatal(err)
		}
		if got := held("Stock list"); got != botID+"|always|true|false" {
			t.Fatalf("routine %s", got)
		}
		routine = rowText(t, db, `select id::text from workflow_definition where name = 'Stock list'`)
		if _, err := save("name", "Stock list", "paused", true, "report", "when_needed", "triggers", jsObjOf("cron", "0 8 * * 1-5")); err != nil {
			t.Fatal(err)
		}
		if got := held("Stock list"); got != botID+"|when_needed|false|false" {
			t.Fatalf("changed routine %s", got)
		}
		if _, err := save("name", "Stock list", "paused", false, "report", "always", "triggers", jsObjOf("cron", "0 7 * * 1-5")); err != nil {
			t.Fatal(err)
		}
		if _, err := save("name", "Feed for the ERP", "report", "never"); err != nil {
			t.Fatal(err)
		}
		if got := held("Feed for the ERP"); got != "none|always|true|false" {
			t.Fatalf("a workflow that reports to no person: %s", got)
		}
		list, err := a.heldRoutines(ctx, "org", botID)
		if err != nil || len(list) != 1 || list[0].Name != "Stock list" || !strings.Contains(heldRoutineLines(list), "workflow id "+routine) {
			t.Fatalf("held routines %+v %v", list, err)
		}
	})

	var mu sync.Mutex
	var turns []agentCoreInput
	answer := "The Leeds warehouse holds 40 rolls."
	a.turnCore = func(ctx context.Context, in agentCoreInput) (axRunResult, error) {
		mu.Lock()
		turns = append(turns, in)
		mu.Unlock()
		return axRunResult{Status: "completed", FinalText: answer}, nil
	}
	last := func() agentCoreInput {
		mu.Lock()
		defer mu.Unlock()
		return turns[len(turns)-1]
	}
	count := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(turns)
	}
	wakes := func() []riverJob { return riverQueueJobs(t, db, "bot_wake", "work_run") }
	fire := func(id string) string {
		t.Helper()
		if err := a.WorkflowRunFire(ctx, jobs.WorkflowRunFireArgs{OrgID: "org", WorkflowID: id, TriggerKind: "cron"}, 1); err != nil {
			t.Fatal(err)
		}
		return rowText(t, db, `select id::text from workflow_run where workflow_id = $1 order by created_at desc limit 1`, id)
	}

	t.Run("a routine runs in the background and its result goes to the inbox of the bot", func(t *testing.T) {
		before := len(wakes())
		first := fire(routine)
		work := last()
		if work.Bot != nil || work.Workflow == nil || work.ThreadID == threadMine {
			t.Fatalf("the routine ran in the chat of the bot: thread %s", work.ThreadID)
		}
		for _, want := range []string{"<held_by>", "This routine belongs to Mochi, the bot of", "Keep the reorder list short.",
			"Amit wants the reorder list on Tuesdays.", "Send me the stock list of the Leeds warehouse."} {
			if !strings.Contains(work.Prompt, want) {
				t.Errorf("the prompt of the background run lacks %q", want)
			}
		}
		if n := rowText(t, db, `select count(*)::text from work_message where thread_id = $1 and role = 'assistant' and content = $2`, threadMine, answer); n != "0" {
			t.Fatal("the result of the background run is in the chat of the bot")
		}
		second := fire(routine)
		queued := wakes()
		if len(queued) != before+2 || !strings.Contains(queued[len(queued)-1].Args, second) {
			t.Fatalf("wake jobs: %+v", queued)
		}
		answer = "Both stock lists are ready. Nothing needs you."
		ran := count()
		if err := a.BotWake(ctx, jobs.BotWakeArgs{OrgID: "org", BotID: botID, WorkflowRunID: first}); err != nil {
			t.Fatal(err)
		}
		if err := a.BotWake(ctx, jobs.BotWakeArgs{OrgID: "org", BotID: botID, WorkflowRunID: second}); err != nil {
			t.Fatal(err)
		}
		if count() != ran+1 {
			t.Fatalf("two results that waited made %d turns of the bot", count()-ran)
		}
		got := last()
		if got.Bot == nil || !got.Bot.Wake || got.ThreadID != threadMine {
			t.Fatalf("not a wake turn of the bot: %+v", got.Bot)
		}
		for _, want := range []string{"<inbox>\n[1 of 2]\nFrom: a routine of yours\nWorkflow: Stock list\nRun state: finished", "[2 of 2]", "The Leeds warehouse holds 40 rolls.",
			"gave this as their job title: Head of purchasing", "<routines>", "- Stock list ("} {
			if !strings.Contains(got.Prompt, want) {
				t.Errorf("the prompt of the bot lacks %q", want)
			}
		}
		if n := rowText(t, db, `select count(*)::text from bot_inbox where bot_id = $1 and taken_at is null`, botID); n != "0" {
			t.Fatalf("%s results still wait", n)
		}
		if n := rowText(t, db, `select count(*)::text from work_message where thread_id = $1 and role = 'assistant' and content = $2`, threadMine, answer); n != "1" {
			t.Fatalf("the bot wrote %s messages", n)
		}
	})

	t.Run("a routine that reports when needed stays silent on a good run", func(t *testing.T) {
		if _, err := save("name", "Stock list", "report", "when_needed", "triggers", jsObjOf("cron", "0 7 * * 1-5")); err != nil {
			t.Fatal(err)
		}
		before := len(wakes())
		quiet := fire(routine)
		if len(wakes()) != before {
			t.Fatal("a good run woke the bot")
		}
		if got := rowText(t, db, `select status || '|' || summary from workflow_run where id = $1`, quiet); !strings.HasPrefix(got, "completed|") {
			t.Fatalf("the run keeps no result for the panel: %s", got)
		}
		loud := fire(routine)
		seed(t, db, `insert into workflow_output (org_id, workflow_run_id, work_run_id, kind, title, body, mood)
			select 'org', id, work_run_id, 'alert', 'Copper foil is below its reorder point', '12 rolls left.', 'act' from workflow_run where id = $1`, loud)
		if err := a.wakeWatchingBots(ctx, loud); err != nil {
			t.Fatal(err)
		}
		if queued := wakes(); len(queued) != before+1 || !strings.Contains(queued[len(queued)-1].Args, loud) {
			t.Fatalf("wake jobs: %+v", queued)
		}
	})

	t.Run("a message of the person takes the results that wait", func(t *testing.T) {
		loud := rowText(t, db, `select id::text from workflow_run where workflow_id = $1 order by created_at desc limit 1`, routine)
		if err := putInbox(ctx, db, "org", botID, loud, ""); err != nil {
			t.Fatal(err)
		}
		w := call(f, "POST", "/api/v1/work/threads/"+threadMine+"/runs", `{"message":"How is the week?"}`, sessionCookie("member"))
		runID, _ := decode(t, w)["runId"].(string)
		if status := waitRun(t, db, runID); status != "completed" {
			t.Fatalf("status %s", status)
		}
		got := last()
		for _, want := range []string{"How is the week?", "<inbox>", "Output (alert, mood act): Copper foil is below its reorder point", "12 rolls left."} {
			if !strings.Contains(got.Prompt, want) {
				t.Errorf("the prompt lacks %q", want)
			}
		}
		ran := count()
		if err := a.BotWake(ctx, jobs.BotWakeArgs{OrgID: "org", BotID: botID, WorkflowRunID: loud}); err != nil {
			t.Fatal(err)
		}
		if count() != ran {
			t.Fatal("a result that the bot took started a second turn")
		}
	})

	t.Run("a message to a busy bot waits on the server and one turn takes all that waits", func(t *testing.T) {
		const busy = "b0970000-0000-4000-8000-000000000001"
		seed(t, db, `insert into work_run (id, org_id, thread_id, backend, status, actor_user_id, actor_role)
			values ($1, 'org', $2, 'ax', 'running', 'member', 'member')`, busy, threadMine)
		post := func(body string) (int, map[string]any) {
			w := call(f, "POST", "/api/v1/work/threads/"+threadMine+"/runs", body, sessionCookie("member"))
			return w.Code, decode(t, w)
		}
		code, first := post(`{"message":"Also check the Leeds stock.","clientRequestId":"held-one"}`)
		if code != 202 || first["waiting"] != true || first["messageId"] == "" {
			t.Fatalf("first: %d %v", code, first)
		}
		if code, again := post(`{"message":"Also check the Leeds stock.","clientRequestId":"held-one"}`); code != 202 || again["messageId"] != first["messageId"] {
			t.Fatalf("a repeated send made a second message: %d %v", code, again)
		}
		if code, _ := post(`{"message":"And the York stock.","clientRequestId":"held-two"}`); code != 202 {
			t.Fatalf("second: %d", code)
		}
		w := call(f, "GET", "/api/v1/work/threads/"+threadMine, "", sessionCookie("member"))
		if n := strings.Count(w.Body.String(), `"waiting":true`); n != 2 {
			t.Fatalf("the chat shows %d waiting messages: %s", n, w.Body)
		}
		ran := count()
		a.wakeForHeld(ctx, "org", threadMine)
		if count() != ran {
			t.Fatal("a turn started while the bot worked")
		}
		seed(t, db, `update work_run set status = 'completed' where id = $1`, busy)
		a.wakeForHeld(ctx, "org", threadMine)
		if count() != ran+1 {
			t.Fatalf("the messages that waited made %d turns", count()-ran)
		}
		if got := last(); !strings.Contains(got.Prompt, "Also check the Leeds stock.\n\nAnd the York stock.") {
			t.Errorf("the prompt lacks the two messages in the order sent")
		}
		if got := rowText(t, db, `select count(*)::text || ' ' || count(distinct m.run_id)::text || ' ' || count(*) filter (where i.taken_at is null)::text
			from bot_inbox i join work_message m on m.id = i.message_id where i.client_request_id in ('held-one', 'held-two')`); got != "2 1 0" {
			t.Fatalf("messages, runs, still waiting: %s", got)
		}
		code, done := post(`{"message":"Also check the Leeds stock.","clientRequestId":"held-one"}`)
		if code != 200 || done["runId"] == nil || done["runId"] == "" {
			t.Fatalf("a repeated send after the turn: %d %v", code, done)
		}
		a.wakeForHeld(ctx, "org", threadMine)
		if count() != ran+1 {
			t.Fatal("a second turn started with nothing waiting")
		}
	})

	t.Run("only the bot of an admin shows the form that connects a source, and the form asks no password of the bot", func(t *testing.T) {
		var events []*jsObj
		setup := func(user string) toolDef {
			core := in
			core.Bot = &botCoreInput{BotID: botID, Actor: runActorRow{UserID: user}}
			core.Emit = func(_ context.Context, event any) error {
				events = append(events, event.(*jsObj))
				return nil
			}
			for _, d := range a.botSetupTools(core) {
				if d.name == "connect_source" {
					return d
				}
			}
			t.Fatal("no connect_source tool")
			return toolDef{}
		}
		if res, err := setup("member").call(ctx, jsObjOf("kind", "postgres")); err != nil || !res.isError || len(events) != 0 {
			t.Fatalf("the bot of a member showed the form: %v %s", err, res.text)
		}
		if res, err := setup("admin").call(ctx, jsObjOf("kind", "sqlite")); err != nil || !res.isError {
			t.Fatalf("a kind that the form does not have passed: %v %s", err, res.text)
		}
		res, err := setup("admin").call(ctx, jsObjOf("kind", "Snowflake", "name", "warehouse"))
		if err != nil || res.isError || len(events) != 1 {
			t.Fatalf("form: %v %s, %d events", err, res.text, len(events))
		}
		if got := jsStringify(events[0], false); got != `{"type":"source_request","source_type":"snowflake","name":"warehouse"}` {
			t.Fatalf("event: %s", got)
		}
	})

	t.Run("a bot gives a routine to another bot of its person only", func(t *testing.T) {
		seed(t, db, `insert into work_thread (id, org_id, title) values
			('00000000-0000-4000-8000-0000000000e1', 'org', 'Helper'), ('00000000-0000-4000-8000-0000000000e2', 'org', 'Stranger')`)
		seed(t, db, `insert into bot (id, org_id, owner_user_id, name, coat, pattern, thread_id) values
			('00000000-0000-4000-8000-0000000000f1', 'org', 'member', 'Helper', 'ginger', 'solid', '00000000-0000-4000-8000-0000000000e1'),
			('00000000-0000-4000-8000-0000000000f2', 'org', 'admin', 'Stranger', 'ginger', 'solid', '00000000-0000-4000-8000-0000000000e2')`)
		if _, err := save("name", "Late orders", "holder", "helper", "triggers", jsObjOf("cron", "0 7 * * 1-5")); err != nil {
			t.Fatal(err)
		}
		if got := held("Late orders"); got != "00000000-0000-4000-8000-0000000000f1|always|true|false" {
			t.Fatalf("holder %s", got)
		}
		if _, err := save("name", "Not mine", "holder", "Stranger", "triggers", jsObjOf("cron", "0 7 * * 1-5")); err == nil || !strings.Contains(err.Error(), "no bot named") {
			t.Fatalf("a routine went to the bot of another person: %v", err)
		}
		seed(t, db, `delete from workflow_definition where name = 'Late orders'`)
	})

	t.Run("a run that the person asked for in the chat always reaches the bot", func(t *testing.T) {
		if _, err := save("name", "Asked check", "report", "when_needed", "triggers", jsObjOf("cron", "0 7 * * 1-5")); err != nil {
			t.Fatal(err)
		}
		asked := rowText(t, db, `select id::text from workflow_definition where name = 'Asked check'`)
		quiet := fire(asked)
		if got := rowText(t, db, `select count(*)::text from bot_inbox where workflow_run_id::text = $1`, quiet); got != "0" {
			t.Fatalf("a quiet timed run reached the inbox: %s", got)
		}
		seed(t, db, `update workflow_run set trigger_payload = '{"askedInChat": true}' where id = $1`, quiet)
		if err := a.wakeWatchingBots(ctx, quiet); err != nil {
			t.Fatal(err)
		}
		if got := rowText(t, db, `select count(*)::text from bot_inbox where workflow_run_id::text = $1 and bot_id::text = '`+botID+`'`, quiet); got != "1" {
			t.Fatalf("the asked run did not reach the inbox: %s", got)
		}
		if text, err := a.botRunEvent(ctx, "org", quiet); err != nil || !strings.Contains(text, "Your person asked for this run in the chat.") {
			t.Fatalf("the bot does not learn that its person asked: %v %q", err, text)
		}
		core := agentCoreInput{OrgID: "org", Bot: &botCoreInput{BotID: botID, Actor: runActorRow{UserID: "member"}}}
		for _, d := range a.botOwnTools(core) {
			if d.name == "run_routine" {
				if res, err := d.call(ctx, jsObjOf("routine", "Late orders of another bot")); err != nil || !strings.Contains(res.text, "you hold no routine") {
					t.Fatalf("a routine that the bot does not hold: %v %s", err, res.text)
				}
			}
		}
		seed(t, db, `delete from bot_inbox where workflow_run_id::text = $1`, quiet)
		seed(t, db, `delete from workflow_definition where id::text = $1`, asked)
	})

	t.Run("the connection form tells the bot of its person the result", func(t *testing.T) {
		thread := rowText(t, db, `select thread_id::text from bot where id::text = '`+botID+`'`)
		owner := rowText(t, db, `select owner_user_id from bot where id::text = '`+botID+`'`)
		waits := func() string {
			return rowText(t, db, `select count(*)::text || ' ' || coalesce(max(note_from || ': ' || note), '') from bot_inbox
				where bot_id::text = '`+botID+`' and note is not null and taken_at is null`)
		}
		queued, messages := len(wakes()), rowText(t, db, `select count(*)::text from work_message where thread_id::text = '`+thread+`'`)
		a.reportSourceForm(ctx, actor{OrgID: "org", UserID: "someone-else", Admin: true}, thread, "the source erp is connected.")
		if got := waits(); got != "0 " {
			t.Fatalf("another person wrote to the inbox of the bot: %s", got)
		}
		a.reportSourceForm(ctx, actor{OrgID: "org", UserID: owner, Admin: true}, thread, "the source erp is not saved. The login is wrong.")
		if got := waits(); got != "1 the connection form in your chat: the source erp is not saved. The login is wrong." {
			t.Fatalf("the report: %s", got)
		}
		if got := rowText(t, db, `select count(*)::text from work_message where thread_id::text = '`+thread+`'`); got != messages {
			t.Fatal("the report wrote a message into the chat")
		}
		if len(wakes()) != queued+1 {
			t.Fatalf("the report queued %d wakes", len(wakes())-queued)
		}
		ran := count()
		note := rowText(t, db, `select id::text from bot_inbox where bot_id::text = '`+botID+`' and note is not null and taken_at is null`)
		if err := a.BotWake(ctx, jobs.BotWakeArgs{OrgID: "org", BotID: botID, InboxID: note}); err != nil {
			t.Fatal(err)
		}
		if count() != ran+1 || !strings.Contains(last().Prompt, "From: the connection form in your chat\nthe source erp is not saved. The login is wrong.") {
			t.Fatalf("the bot did not read the report: %d turns", count()-ran)
		}
		if got := waits(); got != "0 " {
			t.Fatalf("the report still waits: %s", got)
		}
	})

	t.Run("the bot stores the name of its person", func(t *testing.T) {
		core := agentCoreInput{OrgID: "org", Bot: &botCoreInput{BotID: botID, Actor: runActorRow{UserID: "admin"}}}
		for _, d := range a.botSetupTools(core) {
			if d.name == "save_name" {
				if res, err := d.call(ctx, jsObjOf("name", "Maria Lopez")); err != nil || res.isError {
					t.Fatalf("save: %v %s", err, res.text)
				}
			}
		}
		if got := rowText(t, db, `select name from app_user where id = 'admin'`); got != "Maria Lopez" {
			t.Fatalf("the name: %q", got)
		}
	})

	t.Run("the default bot of the admin starts the setup talk and ends it", func(t *testing.T) {
		seed(t, db, `update organization set setup_complete_at = now(), onboarding_done_at = null where id = 'org'`)
		ran, queued := count(), len(wakes())
		if err := a.startSetupTalk(ctx, actor{OrgID: "org", UserID: "admin", Admin: true}); err != nil {
			t.Fatal(err)
		}
		neko := rowText(t, db, `select id::text from bot where org_id = 'org' and owner_user_id = 'admin' and is_default`)
		if len(wakes()) != queued+1 {
			t.Fatalf("the setup talk queued %d wakes", len(wakes())-queued)
		}
		if err := a.BotWake(ctx, jobs.BotWakeArgs{OrgID: "org", BotID: neko, Setup: true}); err != nil {
			t.Fatal(err)
		}
		if count() != ran+1 {
			t.Fatalf("the setup talk made %d turns", count()-ran)
		}
		got := last()
		for _, want := range []string{"<setup>", "The guide named onboarding says how.", "write the first message of the setup talk"} {
			if !strings.Contains(got.Prompt, want) {
				t.Errorf("the prompt lacks %q", want)
			}
		}
		if open, err := a.setupOpen(ctx, "org", botID, "member"); err != nil || open {
			t.Fatalf("the bot of a member runs the setup: %v %v", open, err)
		}
		core := agentCoreInput{OrgID: "org", Bot: &botCoreInput{BotID: neko, Actor: runActorRow{UserID: "admin"}}}
		tool := func(name string, args *jsObj) toolResult {
			for _, d := range a.botSetupTools(core) {
				if d.name == name {
					res, err := d.call(ctx, args)
					if err != nil {
						t.Fatalf("%s: %v", name, err)
					}
					return res
				}
			}
			t.Fatalf("no tool %s", name)
			return toolResult{}
		}
		seed(t, db, `delete from onboarding_wizard where org_id = 'org'`)
		seed(t, db, `delete from customer_profile where org_id = 'org'`)
		if res := tool("finish_setup", jsObjOf()); !strings.Contains(res.text, "the company is not stored yet") {
			t.Fatalf("the setup ended with no company: %s", res.text)
		}
		if open, err := a.setupOpen(ctx, "org", neko, "admin"); err != nil || !open {
			t.Fatalf("the setup closed with no company: %v %v", open, err)
		}
		if res := tool("save_company", jsObjOf("name", "Acme", "description", "Acme sells tools to builders.")); res.isError {
			t.Fatalf("save: %s", res.text)
		}
		if res := tool("finish_setup", jsObjOf()); res.isError {
			t.Fatalf("finish: %s", res.text)
		}
		if open, err := a.setupOpen(ctx, "org", neko, "admin"); err != nil || open {
			t.Fatalf("the setup is open after its end: %v %v", open, err)
		}
		queued = len(wakes())
		if err := a.startSetupTalk(ctx, actor{OrgID: "org", UserID: "admin", Admin: true}); err != nil {
			t.Fatal(err)
		}
		if len(wakes()) != queued {
			t.Fatal("a finished setup started a second setup talk")
		}
	})

	t.Run("a result reaches only the bot that it belongs to", func(t *testing.T) {
		const (
			other    = "b0900000-0000-4000-8000-000000000002"
			stranger = "b0900000-0000-4000-8000-000000000003"
		)
		seed(t, db, `insert into work_thread (id, org_id, title, channel, created_by_user_id, backend_state) values
			('b0950000-0000-4000-8000-000000000002', 'org', 'Biscuit', 'web', 'member', '{}'),
			('b0950000-0000-4000-8000-000000000003', 'org', 'Shadow', 'web', 'admin', '{}')`)
		seed(t, db, `insert into bot (id, org_id, owner_user_id, name, coat, pattern, thread_id) values
			($1, 'org', 'member', 'Biscuit', 'ginger', 'solid', 'b0950000-0000-4000-8000-000000000002'),
			($2, 'org', 'admin', 'Shadow', 'ginger', 'solid', 'b0950000-0000-4000-8000-000000000003')`, other, stranger)
		mine := rowText(t, db, `select id::text from workflow_run where workflow_id = $1 order by created_at desc limit 1`, routine)
		ran := count()
		for _, botID := range []string{other, stranger} {
			if err := a.BotWake(ctx, jobs.BotWakeArgs{OrgID: "org", BotID: botID, WorkflowRunID: mine}); err != nil {
				t.Fatal(err)
			}
		}
		if n := rowText(t, db, `select count(*)::text from bot_inbox where bot_id in ($1, $2)`, other, stranger); n != "0" || count() != ran {
			t.Fatalf("a run of the routine of Mochi reached another bot: %s items, %d turns", n, count()-ran)
		}
		// A routine of one person that names the bot of another person is not that bot's routine.
		seed(t, db, `update workflow_definition set bot_id = $2 where id = $1`, routine, stranger)
		if err := putInbox(ctx, db, "org", stranger, mine, ""); err != nil {
			t.Fatal(err)
		}
		seed(t, db, `update workflow_definition set bot_id = $2 where id = $1`, routine, botID)
		if n := rowText(t, db, `select count(*)::text from bot_inbox where bot_id = $1`, stranger); n != "0" {
			t.Fatal("the bot of another person got the result of a routine that is not its person's")
		}
		// A message of a chat that does not hold the bot is not its message.
		var message string
		if err := db.QueryRow(ctx, `select id::text from work_message where thread_id = $1 order by created_at desc limit 1`, threadMine).Scan(&message); err != nil {
			t.Fatal(err)
		}
		before := len(wakes())
		if err := a.wakeNamedBots(ctx, "org", threadMine, message, "", []chatBot{{ID: stranger, Name: "Shadow"}}); err != nil {
			t.Fatal(err)
		}
		if n := rowText(t, db, `select count(*)::text from bot_inbox where bot_id = $1`, stranger); n != "0" || len(wakes()) != before {
			t.Fatal("a message of a chat that does not hold the bot reached it")
		}
	})

	t.Run("a one-time routine runs once and then ends", func(t *testing.T) {
		if _, err := save("name", "Call Kestrel", "once", true, "triggers", jsObjOf("cron", "26 17 15 12 *")); err != nil {
			t.Fatal(err)
		}
		once := rowText(t, db, `select id::text from workflow_definition where name = 'Call Kestrel'`)
		fire(once)
		if got := rowText(t, db, `select status || '|' || enabled from workflow_definition where id = $1`, once); got != "done|false" {
			t.Fatalf("one-time routine after its run: %s", got)
		}
		if list, err := a.heldRoutines(ctx, "org", botID); err != nil || len(list) != 1 {
			t.Fatalf("held routines after a one-time run: %+v %v", list, err)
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
}
