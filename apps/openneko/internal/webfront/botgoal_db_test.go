package webfront

import (
	"context"
	"strings"
	"testing"

	"github.com/open-neko/neko/apps/openneko/internal/jobs"
)

func TestBotGoals(t *testing.T) {
	f, db := signedInChatFront(t)
	a := f.API
	seedRiver(t, db, f)
	a.turnResolve = fixedBackend("http://unused")
	ctx := context.Background()
	const botID, workRun = "b0a00000-0000-4000-8000-000000000001", "b0a30000-0000-4000-8000-000000000001"
	seed(t, db, `insert into bot (id, org_id, owner_user_id, name, coat, pattern, thread_id) values ($1, 'org', 'member', 'Mochi', 'ginger', 'solid', $2)`, botID, threadMine)

	bot := &botCoreInput{BotID: botID, Actor: runActorRow{UserID: "member"}}
	in := agentCoreInput{OrgID: "org", ThreadID: threadMine, RunID: workRun, Bot: bot}
	tool := func(name string, pairs ...any) toolResult {
		t.Helper()
		for _, d := range append(a.botGoalTools(in), a.botOwnTools(in)...) {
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
	row := func(goal string) string {
		t.Helper()
		return rowText(t, db, `select level || '|' || state || '|' || paused_reason from bot_goal where id = $1`, goal)
	}

	seed(t, db, `insert into bot_goal (org_id, bot_id, text, origin, state) values ('org', $1, 'Keep overdue invoices low.', 'bot', 'offered')`, botID)
	res := tool("set_goal", "goal", "Keep overdue invoices under 10. I count them each day.")
	i := strings.Index(res.text, `"goal_id":"`)
	if res.isError || i < 0 {
		t.Fatal(res.text)
	}
	goal := res.text[i+11 : i+47]
	if got := row(goal); got != "2|active|" {
		t.Fatalf("a new goal: %s", got)
	}
	if got := rowText(t, db, `select count(*)::text from bot_goal where bot_id = $1 and state = 'offered'`, botID); got != "0" {
		t.Fatalf("the open offer stays after the bot set the goal: %s", got)
	}

	member := sessionCookie("member")
	path := "/api/v1/bots/" + botID + "/goals/" + goal

	t.Run("a goal has no timer, and the bot has no tool for one", func(t *testing.T) {
		for _, d := range a.botGoalTools(in) {
			for _, gone := range []string{"set_check_rhythm", "set_next_check"} {
				if d.name == gone {
					t.Fatalf("the bot has the tool %s", d.name)
				}
			}
			for _, p := range d.props {
				if p.name == "level" {
					t.Fatalf("tool %s can set the level", d.name)
				}
			}
		}
		if got := rowText(t, db, `select count(*)::text from information_schema.columns where table_name = 'bot_goal'
			and column_name in ('cron', 'next_check_at', 'same_checks')`); got != "0" {
			t.Fatalf("timer columns: %s", got)
		}
		if err := a.BotWake(ctx, jobs.BotWakeArgs{OrgID: "org", BotID: botID, GoalID: goal, FireAt: "2026-01-01T00:00:00.000Z"}); err != nil {
			t.Fatal(err)
		}
		if got := rowText(t, db, `select count(*)::text from work_run where client_request_id like 'goal-%'`); got != "0" {
			t.Fatalf("an old goal wake started a turn: %s", got)
		}
	})

	t.Run("the bot reads each goal with its level in each turn", func(t *testing.T) {
		list, err := a.botGoals(ctx, botID)
		if err != nil || len(list) != 1 {
			t.Fatalf("goals: %+v %v", list, err)
		}
		lines := botGoalLines(list, "Maria")
		if !strings.Contains(lines, "Keep overdue invoices under 10.") || !strings.Contains(lines, "say what you propose and wait for the word of Maria") {
			t.Fatalf("lines: %s", lines)
		}
	})

	t.Run("the bot writes a note with a number, and reads it in its next turn", func(t *testing.T) {
		tool("record_progress", "goal_id", goal, "note", "12 invoices are overdue. I sent no reminder yet.", "moved", true, "value", 12.0)
		list, err := a.botGoals(ctx, botID)
		if err != nil || len(list[0].Progress) != 1 || list[0].Progress[0].Value == nil || *list[0].Progress[0].Value != 12 || list[0].Progress[0].At == "" {
			t.Fatalf("notes: %+v %v", list, err)
		}
		if lines := botGoalLines(list, "Maria"); !strings.Contains(lines, "12 invoices are overdue. I sent no reminder yet. (measure 12)") {
			t.Fatalf("lines: %s", lines)
		}
	})

	t.Run("the bot rewrites a goal", func(t *testing.T) {
		tool("change_goal", "goal_id", goal, "goal", "Keep overdue invoices under 10. I remind the 5 largest debtors each week.")
		if got := rowText(t, db, `select text from bot_goal where id = $1`, goal); got != "Keep overdue invoices under 10. I remind the 5 largest debtors each week." {
			t.Fatalf("text: %s", got)
		}
		if got := rowText(t, db, `select text from bot_goal_progress where goal_id = $1 order by id desc limit 1`, goal); got != "The goal was rewritten. Before: Keep overdue invoices under 10. I count them each day." {
			t.Fatalf("note: %s", got)
		}
	})

	t.Run("the person rewrites the goal, and the bot keeps what it said before", func(t *testing.T) {
		before := rowText(t, db, `select text from bot_goal where id = $1`, goal)
		if w := call(f, "PATCH", path, `{"text":"  "}`, member); w.Code != 400 {
			t.Fatalf("an empty text: %d", w.Code)
		}
		if w := call(f, "PATCH", path, `{"text":"Keep late orders under 5."}`, sessionCookie("admin")); w.Code != 404 {
			t.Fatalf("another person: %d", w.Code)
		}
		if w := call(f, "PATCH", path, `{"text":" Keep late orders under 5. "}`, member); w.Code != 200 {
			t.Fatalf("rewrite: %d %s", w.Code, w.Body)
		}
		if got := rowText(t, db, `select text from bot_goal where id = $1`, goal); got != "Keep late orders under 5." {
			t.Fatalf("text: %q", got)
		}
		if got := rowText(t, db, `select text from bot_goal_progress where goal_id = $1 order by id desc limit 1`, goal); got != "The goal was rewritten. Before: "+before {
			t.Fatalf("note: %q", got)
		}
		if w := call(f, "PATCH", path, `{"text":"Keep late orders under 5."}`, member); w.Code != 200 {
			t.Fatalf("the same text again: %d", w.Code)
		}
		if got := rowText(t, db, `select count(*)::text from bot_goal_progress where goal_id = $1 and text = $2`, goal, "The goal was rewritten. Before: "+before); got != "1" {
			t.Fatalf("the same text made a second note: %s", got)
		}
		seed(t, db, `update bot_goal set text = $2 where id = $1`, goal, before)
	})

	t.Run("only the person raises the level", func(t *testing.T) {
		if w := call(f, "PATCH", path, `{"level":4}`, member); w.Code != 400 {
			t.Fatalf("level 4: %d", w.Code)
		}
		if w := call(f, "PATCH", path, `{"level":3}`, sessionCookie("admin")); w.Code != 404 {
			t.Fatalf("another person: %d", w.Code)
		}
		if w := call(f, "PATCH", path, `{"level":3}`, member); w.Code != 200 {
			t.Fatalf("level 3: %d %s", w.Code, w.Body)
		}
		if got := row(goal); !strings.HasPrefix(got, "3|") {
			t.Fatalf("level: %s", got)
		}
		list, _ := a.botGoals(ctx, botID)
		if !strings.Contains(botGoalLines(list, "Maria"), "You act for this goal when a go_ahead rule covers the action.") {
			t.Fatal("the bot does not read level 3")
		}
	})

	t.Run("the bot asks for authority with a form, and the answer of the person grants it", func(t *testing.T) {
		seed(t, db, `update bot_goal set level = 2 where id = $1`, goal)
		var events []any
		in.Emit = func(_ context.Context, event any) error { events = append(events, event); return nil }
		defer func() { in.Emit = nil }()
		tool("ask_authority", "goal_id", goal, "authority", "Send a reminder to each customer with an invoice over 30 days late.")
		if len(events) != 1 || jsGet(events[0], "type") != "authority_request" || jsGet(events[0], "bot") != "Mochi" {
			t.Fatalf("form events: %+v", events)
		}
		request, _ := jsGet(events[0], "id").(string)
		ask := "/api/v1/bots/" + botID + "/authority/" + request
		if w := call(f, "GET", ask, "", member); !strings.Contains(w.Body.String(), `"state":"pending"`) {
			t.Fatalf("state: %s", w.Body)
		}
		if w := call(f, "POST", ask, `{"allow":true}`, sessionCookie("admin")); w.Code != 404 {
			t.Fatalf("another person: %d", w.Code)
		}
		if got := row(goal); !strings.HasPrefix(got, "2|") {
			t.Fatalf("the level changed before the answer: %s", got)
		}
		if w := call(f, "POST", ask, `{"allow":true}`, member); w.Code != 200 || !strings.Contains(w.Body.String(), `"state":"allowed"`) {
			t.Fatalf("allow: %d %s", w.Code, w.Body)
		}
		if w := call(f, "POST", ask, `{"allow":false}`, member); !strings.Contains(w.Body.String(), `"state":"allowed"`) {
			t.Fatalf("a second answer changed the first: %s", w.Body)
		}
		if got := rowText(t, db, `select g.level || '|' || (select count(*) from bot_rule r where r.bot_id = g.bot_id and r.kind = 'go_ahead'
			and r.text = 'Send a reminder to each customer with an invoice over 30 days late.') from bot_goal g where id = $1`, goal); got != "3|1" {
			t.Fatalf("level and rule: %s", got)
		}
		if got := rowText(t, db, `select count(*) || '|' || max(note) || '|' || max(note_from) from bot_inbox where bot_id = $1`, botID); got != "1|The answer is yes. You may do this from now on with no question each time: Send a reminder to each customer with an invoice over 30 days late.|the go-ahead form in your chat" {
			t.Fatalf("the answer in the inbox of the bot: %s", got)
		}
		tool("ask_authority", "goal_id", goal, "authority", "Offer a payment plan.")
		second, _ := jsGet(events[1], "id").(string)
		if w := call(f, "POST", "/api/v1/bots/"+botID+"/authority/"+second, `{"allow":false}`, member); !strings.Contains(w.Body.String(), `"state":"declined"`) {
			t.Fatalf("decline: %s", w.Body)
		}
		if got := rowText(t, db, `select count(*) from bot_rule where bot_id = $1`, botID); got != "1" {
			t.Fatalf("rules after a decline: %s", got)
		}
	})

	t.Run("the person pauses and resumes a goal, and the bot page lists it", func(t *testing.T) {
		if w := call(f, "PATCH", path, `{"enabled":false}`, member); w.Code != 200 {
			t.Fatalf("pause: %d", w.Code)
		}
		w := call(f, "GET", "/api/v1/bots/"+botID, "", member)
		for _, want := range []string{`"text":"Keep overdue invoices under 10. I remind the 5 largest debtors each week."`, `"level":3`, `"state":"paused"`, `"text":"12 invoices are overdue. I sent no reminder yet."`, `"value":12`} {
			if !strings.Contains(w.Body.String(), want) {
				t.Errorf("the bot page lacks %s: %s", want, w.Body)
			}
		}
		if w := call(f, "PATCH", path, `{"enabled":true}`, member); w.Code != 200 {
			t.Fatalf("resume: %d", w.Code)
		}
		if got := row(goal); got != "3|active|" {
			t.Fatalf("after resume: %s", got)
		}
	})

	t.Run("the bot ends a goal, and the person can remove one", func(t *testing.T) {
		tool("end_goal", "goal_id", goal, "result", "met", "note", "8 invoices are overdue.")
		if got := rowText(t, db, `select state || '|' || (select text from bot_goal_progress where goal_id = g.id order by id desc limit 1) from bot_goal g where id = $1`, goal); got != "done|Met: 8 invoices are overdue." {
			t.Fatalf("ended goal: %s", got)
		}
		if w := call(f, "GET", "/api/v1/bots/"+botID, "", member); !strings.Contains(w.Body.String(), `"goals":[]`) {
			t.Fatalf("an ended goal shows: %s", w.Body)
		}
		if w := call(f, "DELETE", path, "", member); w.Code != 200 {
			t.Fatalf("delete: %d", w.Code)
		}
		if w := call(f, "DELETE", path, "", member); w.Code != 404 {
			t.Fatalf("second delete: %d", w.Code)
		}
	})
}
