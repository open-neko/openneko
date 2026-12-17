package webfront

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/open-neko/neko/apps/openneko/internal/llm"
)

// After each turn that the person started, one small model step reads the
// turn and picks a step for the bot's goals. Code does the rest: it saves
// a goal, stores an offer, or closes an offer. The person never needs the
// word "goal".

const (
	botGoalOfferGap  = 24 * time.Hour
	botGoalOfferLife = 3 * 24 * time.Hour
	botGoalOfferMax  = 300
	botGoalStepLimit = 12 * time.Second
)

var goalKeeper = llm.Program{
	Signature: `jobDescription?:string "the bot's job, absent when it has none", currentGoals?:string "the outcomes that the bot works on now, absent when it has none", openOffer?:string "the outcome that the bot offered to take on, and that the operator has not answered, absent when there is none", refusedGoals?:string "the outcomes that the operator did not want the bot to take on, absent when there are none", earlierOperatorMessages?:string "the operator's earlier messages in this chat, each with its date", previousBotReply?:string "the end of the bot's reply before this turn", operatorMessage:string "what the operator said this turn", botReply:string "the end of the bot's reply this turn" -> step:class "none, keep, offer, refuse" "what the bot does about its goals after this turn", goal:string "the outcome in one plain sentence that starts with a verb, empty for step none and refuse", doneWhen:string "how to tell that the outcome is met, empty when the operator gave no measure", offer:string "for step offer, one short friendly question to the operator that offers to take the outcome on: to work on it and to report; empty for each other step"`,
	Instruction: `You decide what a bot does about its goals after one turn of a chat. A goal is an outcome that the operator wants reached or kept over days, weeks or months: a number to raise, to lower or to hold, a state to reach, a thing to keep in order. The bot works on each goal by itself: it measures, it plans, it proposes steps and it reports.
Pick one step.
keep: the operator states a wish or a worry about a state over time ("revenue must grow each month", "I want the overdue invoices under ten", "the Leeds stock keeps running out"), or asks the bot to take care of an outcome or to keep watch on something, or says yes to openOffer or to an offer in previousBotReply. For a yes to openOffer, write that outcome as goal, with each change that the operator asked for.
offer: the operator asked about a state that changes over time and that matters to their work, and the bot answered it. Also when earlierOperatorMessages show the same kind of question on an earlier day.
refuse: the operator says no to openOffer.
none: each other turn. A greeting, a thank-you, a one-off task, a question about a fixed fact, a rewrite, or advice is none. An outcome that currentGoals already holds is none. An outcome in refusedGoals is none, unless the operator now asks for it. When openOffer is present and the operator does not answer it, the step is none.
When you are not sure between offer and none, pick none.`,
}

type botGoalStepInput struct {
	OrgID          string
	Bot            threadBot
	Message, Reply string
	// Earlier holds the earlier messages of the person, oldest first, and
	// Previous holds the bot's answer before this turn.
	Earlier  []string
	Previous string
}

// botGoalStep runs the goal step for one finished turn. It returns the
// sentence that offers a goal to the person, or "".
func (a *API) botGoalStep(ctx context.Context, in botGoalStepInput) (string, error) {
	message := jsTrim(in.Message)
	if message == "" {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(ctx, botGoalStepLimit)
	defer cancel()
	var active, fresh int
	var offerID, offered string
	var lastOffer *time.Time
	err := a.DB.QueryRow(ctx, `select
			(select count(*) from bot_goal where bot_id = $1::uuid and state in ('active', 'paused')),
			(select count(*) from bot_goal where bot_id = $1::uuid and state in ('active', 'paused') and created_at > now() - interval '5 minutes'),
			coalesce((select id::text from bot_goal where bot_id = $1::uuid and state = 'offered' and created_at > $2 order by created_at desc limit 1), ''),
			coalesce((select text from bot_goal where bot_id = $1::uuid and state = 'offered' and created_at > $2 order by created_at desc limit 1), ''),
			(select max(created_at) from bot_goal where bot_id = $1::uuid and origin = 'bot')`,
		in.Bot.ID, time.Now().Add(-botGoalOfferLife)).Scan(&active, &fresh, &offerID, &offered, &lastOffer)
	if err != nil || fresh > 0 {
		return "", err
	}
	list := func(sql string) (string, error) {
		rows, err := a.DB.Query(ctx, sql, in.Bot.ID)
		if err != nil {
			return "", err
		}
		texts, err := pgx.CollectRows(rows, pgx.RowTo[string])
		for i, text := range texts {
			texts[i] = "- " + text
		}
		return strings.Join(texts, "\n"), err
	}
	current, err := list(`select text from bot_goal where bot_id = $1::uuid and state in ('active', 'paused') order by created_at`)
	if err != nil {
		return "", err
	}
	refused, err := list(`select text from bot_goal where bot_id = $1::uuid and state = 'done' and ended_as in ('dropped', 'refused')
		order by updated_at desc limit 10`)
	if err != nil {
		return "", err
	}
	values := map[string]any{"operatorMessage": jsSlice(message, 2000), "botReply": utf16Tail(jsTrim(in.Reply), 1500)}
	set := func(name, value string) {
		if value = jsTrim(value); value != "" {
			values[name] = value
		}
	}
	set("jobDescription", in.Bot.Instructions)
	set("currentGoals", current)
	set("openOffer", offered)
	set("refusedGoals", refused)
	set("previousBotReply", utf16Tail(jsTrim(in.Previous), 600))
	earlier := in.Earlier[max(0, len(in.Earlier)-8):]
	set("earlierOperatorMessages", strings.Join(earlier, "\n"))

	res, err := a.hostCalls().Generate(ctx, in.OrgID, "bot_instructions", goalKeeper, values)
	if err != nil {
		return "", err
	}
	step := jsValueString(res.Outputs["step"])
	goal := jsSlice(jsTrim(jsValueString(res.Outputs["goal"])), botGoalMaxChars)
	doneWhen := jsSlice(jsTrim(jsValueString(res.Outputs["doneWhen"])), botGoalMaxChars)
	switch step {
	case "refuse":
		if offerID != "" {
			_, err = a.DB.Exec(ctx, `update bot_goal set state = 'done', ended_as = 'refused', updated_at = now() where id = $1::uuid`, offerID)
		}
		return "", err
	case "keep":
		if goal == "" {
			goal = offered
		}
		if goal == "" || active >= botMaxGoals {
			return "", nil
		}
		if offerID != "" {
			_, err = a.DB.Exec(ctx, `update bot_goal set state = 'active', text = $2, done_when = $3, next_check_at = now(), updated_at = now()
				where id = $1::uuid`, offerID, goal, doneWhen)
			return "", err
		}
		_, err = a.DB.Exec(ctx, `insert into bot_goal (org_id, bot_id, text, done_when, origin, next_check_at)
			select $1, $2::uuid, $3, $4, 'bot', now()
			where not exists (select 1 from bot_goal where bot_id = $2::uuid and state in ('active', 'paused') and lower(text) = lower($3))`,
			in.OrgID, in.Bot.ID, goal, doneWhen)
		return "", err
	case "offer":
		offer := jsSlice(jsTrim(jsValueString(res.Outputs["offer"])), botGoalOfferMax)
		if goal == "" || offer == "" || offerID != "" || active >= botMaxGoals || (lastOffer != nil && time.Since(*lastOffer) < botGoalOfferGap) {
			return "", nil
		}
		if _, err := a.DB.Exec(ctx, `insert into bot_goal (org_id, bot_id, text, done_when, origin, state) values ($1, $2::uuid, $3, $4, 'bot', 'offered')`,
			in.OrgID, in.Bot.ID, goal, doneWhen); err != nil {
			return "", err
		}
		return offer, nil
	}
	return "", nil
}

// botGoalStepInputFor collects what the goal step reads about a turn.
func (a *API) botGoalStepInputFor(ctx context.Context, orgID, threadID, runID string, bot threadBot, message, reply string) (botGoalStepInput, error) {
	in := botGoalStepInput{OrgID: orgID, Bot: bot, Message: message, Reply: reply}
	rows, err := a.DB.Query(ctx, `select role, content, created_at from work_message
		where thread_id = $1::uuid and run_id is distinct from $2::uuid and role in ('user', 'assistant')
		order by created_at desc, id desc limit 30`, threadID, runID)
	if err != nil {
		return in, err
	}
	defer rows.Close()
	for rows.Next() {
		var role, content string
		var at time.Time
		if err := rows.Scan(&role, &content, &at); err != nil {
			return in, err
		}
		content = jsTrim(content)
		switch {
		case content == "":
		case role == "assistant":
			if in.Previous == "" && len(in.Earlier) == 0 {
				in.Previous = content
			}
		default:
			in.Earlier = append([]string{"- " + at.UTC().Format("2 January 2006") + ": " + jsSlice(content, 300)}, in.Earlier...)
		}
	}
	if err := rows.Err(); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return in, err
	}
	return in, nil
}
