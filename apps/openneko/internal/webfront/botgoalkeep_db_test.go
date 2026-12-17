package webfront

import (
	"strings"
	"testing"
)

func TestBotGoalStep(t *testing.T) {
	f, db, g := hostFront(t)
	a := f.API
	ctx := t.Context()
	seedPrimary(t, db, "openai", "gpt-5", `{}`, `{"apiKey":"k"}`)
	const botID, thread = "c3000000-0000-4000-8000-000000000001", "c3100000-0000-4000-8000-000000000001"
	seed(t, db, `insert into work_thread (id, org_id, created_by_user_id, title) values ($1, 'org', 'member', 'Mochi')`, thread)
	seed(t, db, `insert into bot (id, org_id, owner_user_id, name, coat, pattern, thread_id, instructions) values
		($1, 'org', 'member', 'Mochi', 'ink', 'solid', $2, 'Looks after the invoices.')`, botID, thread)
	bot := threadBot{ID: botID, Name: "Mochi", Instructions: "Looks after the invoices."}
	step := func(message, reply string, answer map[string]any) string {
		t.Helper()
		g.reply = answer
		offer, err := a.botGoalStep(ctx, botGoalStepInput{OrgID: "org", Bot: bot, Message: message, Reply: reply,
			Earlier: []string{"- 16 December 2026: How many invoices are overdue?"}, Previous: "12 are overdue."})
		if err != nil {
			t.Fatal(err)
		}
		return offer
	}
	goals := func() string {
		t.Helper()
		return rowText(t, db, `select coalesce(string_agg(text || '|' || state || '|' || origin || '|' || level || '|' || ended_as, ';' order by created_at), '') from bot_goal where bot_id = $1`, botID)
	}

	t.Run("a greeting changes nothing", func(t *testing.T) {
		if offer := step("Thanks!", "You are welcome.", map[string]any{"step": "none", "goal": "", "doneWhen": "", "offer": ""}); offer != "" || goals() != "" {
			t.Fatalf("offer %q goals %s", offer, goals())
		}
		in := g.calls[len(g.calls)-1].request
		if in.Values["jobDescription"] != "Looks after the invoices." || in.Values["previousBotReply"] != "12 are overdue." ||
			!strings.Contains(in.Values["earlierOperatorMessages"].(string), "16 December 2026") || !strings.Contains(in.Signature, `step:class "none, keep, offer, refuse"`) {
			t.Fatalf("the model input: %+v", in.Values)
		}
		if _, has := in.Values["openOffer"]; has {
			t.Fatal("an offer that does not exist went to the model")
		}
	})

	offerAnswer := map[string]any{"step": "offer", "goal": "Keep the overdue invoices low.", "doneWhen": "",
		"offer": "Do you want me to keep watch on the overdue invoices and tell you when the number changes?"}

	t.Run("a question about a state gets one offer, and the same day gets no second one", func(t *testing.T) {
		offer := step("How many invoices are overdue?", "14 are overdue.", offerAnswer)
		if !strings.HasPrefix(offer, "Do you want me to keep watch") || goals() != "Keep the overdue invoices low.|offered|bot|2|" {
			t.Fatalf("offer %q goals %s", offer, goals())
		}
		if offer := step("And how many orders are late?", "3 are late.", map[string]any{"step": "offer", "goal": "Keep late orders low.", "doneWhen": "", "offer": "Shall I watch the late orders?"}); offer != "" {
			t.Fatalf("a second offer: %q", offer)
		}
		if got := g.calls[len(g.calls)-1].request.Values["openOffer"]; got != "Keep the overdue invoices low." {
			t.Fatalf("the open offer did not go to the model: %v", got)
		}
	})

	t.Run("a yes turns the offer into a goal that the bot checks now", func(t *testing.T) {
		step("Yes, tell me when it goes over 20.", "I will.", map[string]any{"step": "keep", "goal": "Keep the overdue invoices at 20 or under.",
			"doneWhen": "The count of overdue invoices is 20 or under.", "offer": ""})
		if got := goals(); got != "Keep the overdue invoices at 20 or under.|active|bot|2|" {
			t.Fatalf("goals %s", got)
		}
		if got := rowText(t, db, `select (next_check_at <= now())::text || '|' || done_when from bot_goal where bot_id = $1`, botID); got != "true|The count of overdue invoices is 20 or under." {
			t.Fatalf("the goal row: %s", got)
		}
	})

	t.Run("a goal that the bot holds is not made twice, and a new goal skips the step", func(t *testing.T) {
		before := len(g.calls)
		step("I want the overdue invoices at 20 or under.", "Noted.", map[string]any{"step": "keep", "goal": "keep the overdue invoices at 20 or under.", "doneWhen": "", "offer": ""})
		if len(g.calls) != before {
			t.Fatal("the model was asked in the turn that made a goal")
		}
		seed(t, db, `update bot_goal set created_at = now() - interval '2 days' where bot_id = $1`, botID)
		step("I want the overdue invoices at 20 or under.", "Noted.", map[string]any{"step": "keep", "goal": "keep the overdue invoices at 20 or under.", "doneWhen": "", "offer": ""})
		if got := goals(); strings.Count(got, ";") != 0 {
			t.Fatalf("goals %s", got)
		}
	})

	t.Run("a no closes the offer, and the model learns what the person refused", func(t *testing.T) {
		if offer := step("How many orders are late?", "3 are late.", map[string]any{"step": "offer", "goal": "Keep late orders low.", "doneWhen": "", "offer": "Shall I watch the late orders?"}); offer == "" {
			t.Fatal("no offer after two days")
		}
		step("No, leave that.", "Fine.", map[string]any{"step": "refuse", "goal": "", "doneWhen": "", "offer": ""})
		if got := goals(); !strings.HasSuffix(got, ";Keep late orders low.|done|bot|2|refused") {
			t.Fatalf("goals %s", got)
		}
		step("Thanks", "Sure.", map[string]any{"step": "none", "goal": "", "doneWhen": "", "offer": ""})
		if got := g.calls[len(g.calls)-1].request.Values["refusedGoals"]; got != "- Keep late orders low." {
			t.Fatalf("refused goals: %v", got)
		}
	})

	t.Run("a wish with no offer becomes a goal", func(t *testing.T) {
		step("The Leeds stock keeps running out.", "I see.", map[string]any{"step": "keep", "goal": "Keep the Leeds stock above its reorder point.", "doneWhen": "", "offer": ""})
		if got := goals(); !strings.Contains(got, "Keep the Leeds stock above its reorder point.|active|bot|2|") {
			t.Fatalf("goals %s", got)
		}
	})
}
