package webfront

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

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
		return rowText(t, db, `select level || '|' || state || '|' || paused_reason || '|' || same_checks from bot_goal where id = $1`, goal)
	}

	seed(t, db, `insert into bot_goal (org_id, bot_id, text, origin, state) values ('org', $1, 'Keep overdue invoices low.', 'bot', 'offered')`, botID)
	res := tool("set_goal", "goal", "Keep overdue invoices under 10. I count them each day.")
	i := strings.Index(res.text, `"goal_id":"`)
	if res.isError || i < 0 {
		t.Fatal(res.text)
	}
	goal := res.text[i+11 : i+47]
	if got := row(goal); got != "2|active||0" {
		t.Fatalf("a new goal: %s", got)
	}
	if got := rowText(t, db, `select count(*)::text from bot_goal where bot_id = $1 and state = 'offered'`, botID); got != "0" {
		t.Fatalf("the open offer stays after the bot set the goal: %s", got)
	}

	t.Run("the bot records a check and sets the next one within the limits", func(t *testing.T) {
		tool("record_progress", "goal_id", goal, "note", "14 invoices are overdue.", "moved", true, "value", float64(14))
		tool("set_next_check", "goal_id", goal, "minutes", float64(1))
		if got := rowText(t, db, `select (next_check_at between now() + interval '14 minutes' and now() + interval '16 minutes')::text from bot_goal where id = $1`, goal); got != "true" {
			t.Fatalf("a check in one minute passed: %s", got)
		}
		if res := tool("record_progress", "goal_id", "b0a90000-0000-4000-8000-000000000009", "note", "x", "moved", true); !res.isError {
			t.Fatalf("a goal of no bot: %s", res.text)
		}
	})

	var mu sync.Mutex
	var turns []agentCoreInput
	a.turnCore = func(ctx context.Context, in agentCoreInput) (axRunResult, error) {
		mu.Lock()
		turns = append(turns, in)
		mu.Unlock()
		return axRunResult{Status: "completed", FinalText: "12 invoices are overdue."}, nil
	}
	check := func(at time.Time) {
		t.Helper()
		if err := a.BotWake(ctx, jobs.BotWakeArgs{OrgID: "org", BotID: botID, GoalID: goal, FireAt: jsTime(at)}); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("a goal whose time came wakes the bot, and the check asks first", func(t *testing.T) {
		now := time.Now().UTC()
		if n, err := a.fireDueBotGoals(ctx, now); err != nil || n != 0 {
			t.Fatalf("fired before the time: %d %v", n, err)
		}
		seed(t, db, `update bot_goal set next_check_at = $2 where id = $1`, goal, now.Add(-time.Minute))
		if n, err := a.fireDueBotGoals(ctx, now); err != nil || n != 1 {
			t.Fatalf("fired %d %v", n, err)
		}
		if n, err := a.fireDueBotGoals(ctx, now); err != nil || n != 0 {
			t.Fatalf("fired again: %d %v", n, err)
		}
		if got := rowText(t, db, `select (next_check_at > now() + interval '23 hours')::text || '|' || same_checks from bot_goal where id = $1`, goal); got != "true|1" {
			t.Fatalf("after the fire: %s", got)
		}
		check(now)
		check(now)
		mu.Lock()
		defer mu.Unlock()
		if len(turns) != 1 {
			t.Fatalf("turns = %d", len(turns))
		}
		got := turns[0]
		if got.Bot == nil || !got.Bot.Wake || !got.Bot.AskFirst {
			t.Fatalf("not a check that asks first: %+v", got.Bot)
		}
		for _, want := range []string{"<goal>\nGoal: Keep overdue invoices under 10. I count them each day.", "Rhythm of your checks: none set",
			"say what you propose and wait for the word of", "14 invoices are overdue. (measure 14)", "<goals>", "goal_id " + goal} {
			if !strings.Contains(got.Prompt, want) {
				t.Errorf("the prompt lacks %q", want)
			}
		}
	})

	t.Run("a check at level 2 approves no action", func(t *testing.T) {
		bot.Wake, bot.AskFirst = true, true
		defer func() { bot.Wake, bot.AskFirst = false, false }()
		res := tool("decide_action", "action_id", "b0a90000-0000-4000-8000-000000000008", "decision", "approve")
		if !res.isError || !strings.Contains(res.text, "this goal asks first") {
			t.Fatalf("approved: %s", res.text)
		}
	})

	t.Run("the bot rewrites the goal and sets a rhythm that the next fire follows", func(t *testing.T) {
		tool("change_goal", "goal_id", goal, "goal", "Keep overdue invoices under 10. I remind the 5 largest debtors each week.")
		if got := rowText(t, db, `select text from bot_goal_progress where goal_id = $1 order by id desc limit 1`, goal); got != "The goal was rewritten. Before: Keep overdue invoices under 10. I count them each day." {
			t.Fatalf("the note of the rewrite: %s", got)
		}
		if res := tool("set_check_rhythm", "goal_id", goal, "cron", "* * * * *", "timezone", "UTC"); !res.isError {
			t.Fatalf("a check each minute passed: %s", res.text)
		}
		tool("set_check_rhythm", "goal_id", goal, "cron", "0 9 * * *", "timezone", "Europe/Berlin")
		now := time.Now().UTC()
		seed(t, db, `update bot_goal set next_check_at = $2 where id = $1`, goal, now.Add(-time.Minute))
		if n, err := a.fireDueBotGoals(ctx, now); err != nil || n != 1 {
			t.Fatalf("fired %d %v", n, err)
		}
		if got := rowText(t, db, `select to_char(next_check_at at time zone 'Europe/Berlin', 'HH24:MI') from bot_goal where id = $1`, goal); got != "09:00" {
			t.Fatalf("the next check is at %s", got)
		}
		seed(t, db, `update bot_goal set same_checks = 0 where id = $1`, goal)
	})

	member := sessionCookie("member")
	path := "/api/v1/bots/" + botID + "/goals/" + goal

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
		seed(t, db, `delete from bot_goal_progress where goal_id = $1 and text like 'The goal was rewritten%'`, goal)
		seed(t, db, `update bot_goal set text = $2 where id = $1`, goal, before)
	})

	t.Run("only the person raises the level, and the next check tells the bot", func(t *testing.T) {
		for _, d := range a.botGoalTools(in) {
			for _, p := range d.props {
				if p.name == "level" || d.name == "set_level" {
					t.Fatalf("tool %s can set the level", d.name)
				}
			}
		}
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
		at := time.Now().UTC().Add(time.Second)
		check(at)
		mu.Lock()
		defer mu.Unlock()
		got := turns[len(turns)-1]
		if got.Bot.AskFirst || !strings.Contains(got.Prompt, "when a go_ahead rule covers the action") {
			t.Fatalf("the check at level 3 asks first: %+v", got.Bot)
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
		seed(t, db, `update bot_goal set next_check_at = now() - interval '1 hour' where id = $1`, goal)
		if n, err := a.fireDueBotGoals(ctx, time.Now().UTC()); err != nil || n != 0 {
			t.Fatalf("a paused goal fired: %d %v", n, err)
		}
		before := len(turns)
		check(time.Now().UTC().Add(2 * time.Second))
		if len(turns) != before {
			t.Fatal("a paused goal woke the bot")
		}
		w := call(f, "GET", "/api/v1/bots/"+botID, "", member)
		for _, want := range []string{`"text":"Keep overdue invoices under 10. I remind the 5 largest debtors each week."`, `"rhythm":"`, `"level":3`, `"state":"paused"`, `"pausedReason":"person"`, `"text":"14 invoices are overdue."`, `"value":14`} {
			if !strings.Contains(w.Body.String(), want) {
				t.Errorf("the bot page lacks %s: %s", want, w.Body)
			}
		}
		if w := call(f, "PATCH", path, `{"enabled":true}`, member); w.Code != 200 {
			t.Fatalf("resume: %d", w.Code)
		}
		if got := row(goal); got != "3|active||0" {
			t.Fatalf("after resume: %s", got)
		}
	})

	t.Run("a goal with no change in five checks pauses after one last wake", func(t *testing.T) {
		seed(t, db, `update bot_goal set same_checks = $2, next_check_at = now() - interval '1 minute' where id = $1`, goal, botGoalSameChecks-1)
		now := time.Now().UTC()
		if n, err := a.fireDueBotGoals(ctx, now); err != nil || n != 1 {
			t.Fatalf("fired %d %v", n, err)
		}
		if got := row(goal); got != "3|paused|no_progress|0" {
			t.Fatalf("after the last check: %s", got)
		}
		check(now.Add(3 * time.Second))
		mu.Lock()
		last := turns[len(turns)-1]
		mu.Unlock()
		if !strings.Contains(last.Prompt, "This goal is now paused: 5 checks in a row found nothing new and took no step.") {
			t.Fatal("the last check does not say that the goal is paused")
		}
	})

	t.Run("a goal has a limit of checks for each day", func(t *testing.T) {
		seed(t, db, `update bot_goal set state = 'active', paused_reason = '', next_check_at = now() - interval '1 minute' where id = $1`, goal)
		seed(t, db, `insert into work_run (org_id, thread_id, backend, status, client_request_id)
			select 'org', $1, 'test', 'completed', 'goal-' || $2 || '-fill-' || n from generate_series(1, $3) n`, threadMine, goal, botGoalDailyChecks)
		if n, err := a.fireDueBotGoals(ctx, time.Now().UTC()); err != nil || n != 0 {
			t.Fatalf("fired past the limit: %d %v", n, err)
		}
		if got := rowText(t, db, `select (next_check_at > now() + interval '50 minutes')::text from bot_goal where id = $1`, goal); got != "true" {
			t.Fatalf("the goal does not wait: %s", got)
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
