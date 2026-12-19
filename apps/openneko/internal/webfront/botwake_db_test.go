package webfront

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/open-neko/neko/apps/openneko/internal/jobs"
)

func TestBotActsOnAnEvent(t *testing.T) {
	f, db := signedInChatFront(t)
	a := f.API
	seedRiver(t, db, f)
	a.turnResolve = fixedBackend("http://unused")
	ctx := context.Background()
	const (
		botID    = "b0800000-0000-4000-8000-000000000001"
		mine     = "b0810000-0000-4000-8000-000000000001"
		theirs   = "b0810000-0000-4000-8000-000000000002"
		thread   = "b0820000-0000-4000-8000-000000000001"
		workRun  = "b0830000-0000-4000-8000-000000000001"
		run      = "b0840000-0000-4000-8000-000000000001"
		oldOut   = "b0850000-0000-4000-8000-000000000001"
		newOut   = "b0850000-0000-4000-8000-000000000002"
		ownAsk   = "b0860000-0000-4000-8000-000000000001"
		groupAsk = "b0860000-0000-4000-8000-000000000002"
		policy   = "b0870000-0000-4000-8000-000000000001"
	)
	seed(t, db, `insert into bot (id, org_id, owner_user_id, name, coat, pattern, thread_id)
		values ($1, 'org', 'member', 'Mochi', 'ginger', 'solid', $2)`, botID, threadMine)
	seed(t, db, `insert into workflow_definition (id, org_id, name, owner_user_id) values
		($1, 'org', 'Late orders', 'member'), ($2, 'org', 'Payroll check', 'admin')`, mine, theirs)
	seed(t, db, `insert into work_thread (id, org_id) values ($1, 'org')`, thread)
	seed(t, db, `insert into work_run (id, org_id, thread_id, backend, status) values ($1, 'org', $2, 'test', 'completed')`, workRun, thread)
	seed(t, db, `insert into workflow_run (id, org_id, workflow_id, thread_id, work_run_id, trigger_kind, status)
		values ($1, 'org', $2, $3, $4, 'manual', 'completed')`, run, mine, thread, workRun)
	seed(t, db, `insert into workflow_output (id, org_id, workflow_run_id, work_run_id, kind, title, body, created_at)
		values ($1, 'org', $2, $3, 'alert', 'An old output', '', now() - interval '1 hour')`, oldOut, run, workRun)

	in := agentCoreInput{OrgID: "org", RunID: workRun, Bot: &botCoreInput{BotID: botID, Actor: runActorRow{UserID: "member"}}}
	tool := func(in agentCoreInput, name string, pairs ...any) toolResult {
		t.Helper()
		for _, d := range a.botOwnTools(in) {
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

	t.Run("a bot watches only a workflow that its person can see", func(t *testing.T) {
		if res := tool(in, "watch_workflow", "workflow", "Payroll check"); !res.isError {
			t.Fatalf("the bot watches a workflow of another person: %s", res.text)
		}
		if res := tool(in, "watch_workflow", "workflow", "late orders"); res.isError {
			t.Fatal(res.text)
		}
		tool(in, "watch_workflow", "workflow", mine)
		if got := rowText(t, db, `select count(*)::text || ' ' || max(filter->>'workflow_id') from subscription where bot_id = $1`, botID); got != "1 "+mine {
			t.Fatalf("subscriptions: %s", got)
		}
		if res := tool(in, "list_workflows"); !strings.Contains(res.text, "Late orders") || strings.Contains(res.text, "Payroll check") {
			t.Fatalf("workflow list: %s", res.text)
		}
	})

	var sub liveSubscription
	subs, err := a.enabledSubscriptions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range subs {
		if s.BotID == botID {
			sub = s
		}
	}
	if sub.ID == "" || sub.WorkflowID != "" {
		t.Fatalf("the bot's subscription is not live: %+v", subs)
	}

	t.Run("an output from before the watch does not match", func(t *testing.T) {
		var filter map[string]any
		if err := json.Unmarshal(sub.Filter, &filter); err != nil {
			t.Fatal(err)
		}
		query, args := workflowOutputQuery(filter, "org")
		var row string
		if err := db.QueryRow(ctx, query, args...).Scan(&row); err == nil {
			t.Fatalf("an old output matched: %s", row)
		}
		seed(t, db, `insert into workflow_output (id, org_id, workflow_run_id, work_run_id, kind, title, body, created_at)
			values ($1, 'org', $2, $3, 'alert', 'Three orders are late', 'Orders 11, 12 and 13 passed their ship date.', now() + interval '1 minute')`,
			newOut, run, workRun)
		if err := db.QueryRow(ctx, query, args...).Scan(&row); err != nil || !strings.Contains(row, newOut) {
			t.Fatalf("the new output did not match: %s %v", row, err)
		}
	})

	var observation string
	t.Run("a match queues one wake", func(t *testing.T) {
		m := outputMatch{ID: newOut, OrgID: "org", WorkflowRunID: run, Kind: "alert", Title: "Three orders are late", CreatedAt: "2026-12-14T10:00:00Z"}
		decisions := make(chan matchDecision, 2)
		var both sync.WaitGroup
		for range 2 {
			both.Go(func() {
				d, err := a.handleOutputMatch(ctx, sub, m)
				if err != nil {
					t.Error(err)
				}
				decisions <- d
			})
		}
		both.Wait()
		close(decisions)
		for d := range decisions {
			if d.ObservationID != "" {
				if observation != "" {
					t.Fatalf("two copies woke the bot for one output: %s and %s", observation, d.ObservationID)
				}
				observation = d.ObservationID
			}
		}
		if observation == "" {
			t.Fatal("no copy woke the bot")
		}
		if d, err := a.handleOutputMatch(ctx, sub, m); err != nil || d.Dropped == "" {
			t.Fatalf("second match: %+v %v", d, err)
		}
		queued := riverQueueJobs(t, db, "bot_wake", "work_run")
		if len(queued) != 1 || !strings.Contains(queued[0].Args, observation) || !strings.Contains(queued[0].Args, botID) {
			t.Fatalf("wake jobs: %+v", queued)
		}
		if got := rowText(t, db, `select consumer_kind || ' ' || consumer_user_id from observation where id = $1`, observation); got != "bot member" {
			t.Fatalf("observation: %s", got)
		}
	})

	var mu sync.Mutex
	var turns []agentCoreInput
	a.turnCore = func(ctx context.Context, in agentCoreInput) (axRunResult, error) {
		mu.Lock()
		turns = append(turns, in)
		mu.Unlock()
		return axRunResult{Status: "completed", FinalText: "Three orders are late: 11, 12 and 13."}, nil
	}
	wake := jobs.BotWakeArgs{OrgID: "org", BotID: botID, ObservationID: observation}

	t.Run("a wake waits while the bot has a turn in progress", func(t *testing.T) {
		seed(t, db, `insert into work_run (id, org_id, thread_id, backend, status) values ('b0880000-0000-4000-8000-000000000001', 'org', $1, 'test', 'running')`, threadMine)
		if err := a.BotWake(ctx, wake); !errors.Is(err, jobs.ErrBotBusy) {
			t.Fatalf("err = %v", err)
		}
		seed(t, db, `update work_run set status = 'completed' where id = 'b0880000-0000-4000-8000-000000000001'`)
	})

	t.Run("a wake writes one chat message with no message from the person", func(t *testing.T) {
		tool(in, "save_rule", "kind", "ask_first", "text", "Ask me before you cancel an order.")
		tool(in, "save_rule", "kind", "ask_first", "text", "ask me before you cancel an order.")
		if n := rowText(t, db, `select count(*)::text from bot_rule where kind = 'ask_first'`); n != "1" {
			t.Fatalf("ask_first rules = %s", n)
		}
		before := rowText(t, db, `select count(*)::text from work_message where thread_id = $1 and role = 'user'`, threadMine)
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
		if got.Bot == nil || !got.Bot.Wake || got.Bot.BotID != botID {
			t.Fatalf("not a wake turn: %+v", got.Bot)
		}
		for _, want := range []string{"<event>", "Workflow: Late orders", "Three orders are late", "Orders 11, 12 and 13", "<wake>",
			"[ask_first] Ask me before you cancel an order.", "<watched_workflows>", "Late orders (workflow id " + mine + ")"} {
			if !strings.Contains(got.Prompt, want) {
				t.Errorf("the prompt lacks %q", want)
			}
		}
		if strings.Contains(got.Prompt, "<current_user_message>") {
			t.Error("the wake prompt holds a user message")
		}
		if after := rowText(t, db, `select count(*)::text from work_message where thread_id = $1 and role = 'user'`, threadMine); after != before {
			t.Errorf("user messages %s -> %s", before, after)
		}
		if got := rowText(t, db, `select r.kind || ' ' || r.status || ' ' || r.actor_user_id || ' ' || m.content from work_run r
			join work_message m on m.run_id = r.id and m.role = 'assistant' where r.client_request_id = $1`, "wake-"+observation); got != "bot completed member Three orders are late: 11, 12 and 13." {
			t.Fatalf("wake run: %s", got)
		}
	})

	seed(t, db, `insert into action_request (id, org_id, scope, kind, status, payload, actor_user_id, summary) values
		($1, 'org', 'external', 'contract.note', 'pending_approval', '{}', 'member', 'Hold order 11')`, ownAsk)
	woken := in
	woken.Bot = &botCoreInput{BotID: botID, Actor: in.Bot.Actor, Wake: true}

	t.Run("in a wake the bot approves only with a go_ahead rule", func(t *testing.T) {
		if res := tool(in, "list_waiting_actions"); !strings.Contains(res.text, ownAsk) || !strings.Contains(res.text, "Hold order 11") {
			t.Fatalf("waiting actions: %s", res.text)
		}
		res := tool(woken, "decide_action", "action_id", ownAsk, "decision", "approve")
		if !res.isError || !strings.Contains(res.text, "go_ahead") {
			t.Fatalf("approved with no go_ahead rule: %+v", res)
		}
		if got := rowText(t, db, `select status from action_request where id = $1`, ownAsk); got != "pending_approval" {
			t.Fatalf("status %s", got)
		}
		saved := tool(in, "save_rule", "kind", "go_ahead", "text", "Hold a late order without asking.")
		if res := tool(woken, "decide_action", "action_id", ownAsk, "decision", "approve"); res.isError {
			t.Fatal(res.text)
		}
		if got := rowText(t, db, `select status || ' ' || approved_by_user_id from action_request where id = $1`, ownAsk); got != "approved member" {
			t.Fatalf("status %s", got)
		}
		if len(actionJobs(t, db)) != 1 {
			t.Fatal("the approved action has no execute job")
		}
		var rule struct {
			RuleID string `json:"rule_id"`
		}
		if err := json.Unmarshal([]byte(saved.text), &rule); err != nil || rule.RuleID == "" {
			t.Fatalf("rule: %s", saved.text)
		}
		tool(in, "remove_rule", "rule_id", rule.RuleID)
		if got := rowText(t, db, `select count(*)::text from bot_rule where bot_id = $1 and kind = 'go_ahead'`, botID); got != "0" {
			t.Fatalf("go_ahead rules: %s", got)
		}
	})

	t.Run("the bot cannot approve a request that names another approver", func(t *testing.T) {
		seed(t, db, `insert into action_policy (id, org_id, name, mode, enabled, approver_group_id)
			select $1, 'org', 'Admins approve', 'approval_required', true, id from user_group where org_id = 'org' and slug = 'administrators'`, policy)
		seed(t, db, `insert into action_request (id, org_id, scope, kind, status, payload, actor_user_id, policy_id) values
			($1, 'org', 'external', 'contract.note', 'pending_approval', '{}', 'member', $2)`, groupAsk, policy)
		res := tool(in, "decide_action", "action_id", groupAsk, "decision", "approve")
		if !res.isError || !strings.Contains(res.text, "approver group") {
			t.Fatalf("approved for another approver: %+v", res)
		}
	})

	t.Run("an approval that needs a passkey stays with the person", func(t *testing.T) {
		seed(t, db, `update action_request set policy_id = null where id = $1`, groupAsk)
		seed(t, db, `insert into app_passkey (org_id, user_id, credential_id, public_key, name) values ('org', 'member', 'cred-member', 'key', 'Phone')`)
		res := tool(in, "decide_action", "action_id", groupAsk, "decision", "approve")
		if !res.isError || !strings.Contains(res.text, "passkey") {
			t.Fatalf("approved with no passkey: %+v", res)
		}
		if res := tool(in, "decide_action", "action_id", groupAsk, "decision", "reject", "reason", "Not needed"); res.isError {
			t.Fatal(res.text)
		}
		if got := rowText(t, db, `select status || ' ' || rejection_reason from action_request where id = $1`, groupAsk); got != "rejected Not needed" {
			t.Fatalf("status %s", got)
		}
	})

	t.Run("the bot shows the approval card of a waiting action", func(t *testing.T) {
		const cardAsk = "b0860000-0000-4000-8000-000000000003"
		seed(t, db, `insert into action_request (id, org_id, scope, kind, status, payload, actor_user_id, summary) values
			($1, 'org', 'external', 'contract.note', 'pending_approval', '{}', 'member', 'Hold order 12')`, cardAsk)
		var events []any
		shows := in
		shows.Emit = func(_ context.Context, event any) error {
			events = append(events, event)
			return nil
		}
		if res := tool(shows, "show_action", "action_id", cardAsk); res.isError {
			t.Fatal(res.text)
		}
		if len(events) != 1 || jsGet(events[0], "type") != "action_request_emit" || jsGet(events[0], "action_request_id") != cardAsk ||
			jsGet(events[0], "decision") != "pending_approval" || jsGet(events[0], "summary") != "Hold order 12" {
			t.Fatalf("events: %+v", events)
		}
		if res := tool(shows, "show_action", "action_id", ownAsk); !res.isError || len(events) != 1 {
			t.Fatalf("a decided action got a card: %+v", res)
		}
	})

	t.Run("the bot page lists the rules and the watched workflows", func(t *testing.T) {
		w := call(f, "GET", "/api/v1/bots/"+botID, "", sessionCookie("member"))
		body := w.Body.String()
		if w.Code != 200 || !strings.Contains(body, `"kind":"ask_first","text":"Ask me before you cancel an order."`) ||
			!strings.Contains(body, `"workflowId":"`+mine+`","workflow":"Late orders"`) {
			t.Fatalf("%d %s", w.Code, body)
		}
	})

	t.Run("a stopped watch has no subscription", func(t *testing.T) {
		tool(in, "stop_watch", "workflow", "Late orders")
		if got := rowText(t, db, `select count(*)::text from subscription where bot_id = $1`, botID); got != "0" {
			t.Fatalf("subscriptions: %s", got)
		}
	})
}
