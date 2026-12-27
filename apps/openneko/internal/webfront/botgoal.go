package webfront

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/open-neko/neko/apps/openneko/internal/jobs"
)

// A goal is one paragraph: an outcome that the person of a bot wants
// reached or kept. The bot reads its goals in each turn. A goal has no
// timer: work at set times is a routine. The bot writes a note with a date
// each time it works on a goal. A goal starts at level 2: the bot
// asks before each action. Only the person raises a goal to level 3, where
// the bot acts when a go_ahead rule covers the action.

const (
	botMaxGoals         = 10
	botGoalMaxChars     = 1000
	botGoalNoteMaxChars = 600
	botGoalShownNotes   = 3
)

type botGoalNote struct {
	Text  string   `json:"text"`
	Moved bool     `json:"moved"`
	Value *float64 `json:"value"`
	At    string   `json:"at"`
}

type botGoal struct {
	ID    string `json:"id"`
	Text  string `json:"text"`
	Level int    `json:"level"`
	State string `json:"state"`
	// Progress holds the newest notes of the bot on the goal, newest first.
	Progress []botGoalNote `json:"progress"`
}

// botGoals gives the goals of a bot that are not done, each with its newest
// notes.
func (a *API) botGoals(ctx context.Context, botID string) ([]botGoal, error) {
	rows, err := a.DB.Query(ctx, `select id::text, text, level, state from bot_goal
		where bot_id = $1::uuid and state in ('active', 'paused') order by created_at, id`, botID)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (botGoal, error) {
		g := botGoal{Progress: []botGoalNote{}}
		return g, row.Scan(&g.ID, &g.Text, &g.Level, &g.State)
	})
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].Progress, err = a.botGoalNotes(ctx, list[i].ID, botGoalShownNotes); err != nil {
			return nil, err
		}
	}
	return list, nil
}

func (a *API) botGoalNotes(ctx context.Context, goalID string, limit int) ([]botGoalNote, error) {
	rows, err := a.DB.Query(ctx, `select text, moved, value, created_at from bot_goal_progress where goal_id = $1::uuid order by id desc limit $2`, goalID, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (botGoalNote, error) {
		var n botGoalNote
		var at time.Time
		err := row.Scan(&n.Text, &n.Moved, &n.Value, &at)
		n.At = jsTime(at)
		return n, err
	})
}

func botGoalLevelLine(level int, person string) string {
	if level == 3 {
		return "You act for this goal when a go_ahead rule covers the action. For each other action, say what you propose and wait for the word of " + person + "."
	}
	return "For each action toward this goal, say what you propose and wait for the word of " + person + "."
}

func botGoalLines(list []botGoal, person string) string {
	lines := make([]string, len(list))
	for i, g := range list {
		lines[i] = fmt.Sprintf("- %s (goal_id %s%s)\n  %s", g.Text, g.ID, pick(g.State == "paused", ", paused", ""), botGoalLevelLine(g.Level, person))
		for _, n := range g.Progress {
			measure := ""
			if n.Value != nil {
				measure = " (measure " + jsNumberString(*n.Value) + ")"
			}
			lines[i] += fmt.Sprintf("\n  Your note of %s: %s%s", n.At, n.Text, measure)
		}
	}
	return strings.Join(lines, "\n")
}

func (a *API) botGoalTools(in agentCoreInput) []toolDef {
	botID, orgID := in.Bot.BotID, in.OrgID
	const result = " The result's content[0] is JSON text; read it with JSON.parse."
	owned := func(ctx context.Context, args *jsObj) (string, error) {
		id := jsTrim(stringArg(args, "goal_id"))
		if !isUUID(id) {
			return "", doorRefusal("no such goal")
		}
		var found bool
		err := a.DB.QueryRow(ctx, `select exists (select 1 from bot_goal where bot_id = $1::uuid and id = $2::uuid and state in ('active', 'paused'))`, botID, id).Scan(&found)
		if err == nil && !found {
			err = doorRefusal("no such goal")
		}
		return id, err
	}
	return []toolDef{
		{server: "neko_bot", name: "set_goal",
			description: "Take on an outcome for your person as a goal. goal is one short paragraph: the outcome to reach or to keep, and how you measure it." + result,
			props:       []toolProp{strProp("goal", 1, botGoalMaxChars, true)},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				text := jsTrim(stringArg(args, "goal"))
				if text == "" {
					return botJSON(nil, doorRefusal("goal must say the outcome"))
				}
				var count int
				if err := a.DB.QueryRow(ctx, `select count(*) from bot_goal where bot_id = $1::uuid and state in ('active', 'paused')`, botID).Scan(&count); err != nil {
					return toolResult{}, err
				}
				if count >= botMaxGoals {
					return botJSON(nil, doorRefusal("you hold the most goals that a bot can hold; end one first"))
				}
				var id string
				err := a.DB.QueryRow(ctx, `with answered as (delete from bot_goal where bot_id = $2::uuid and state = 'offered')
					insert into bot_goal (org_id, bot_id, text) values ($1, $2::uuid, $3)
					returning id::text`, orgID, botID, text).Scan(&id)
				return botJSON(map[string]any{"goal_id": id}, err)
			}},
		{server: "neko_bot", name: "change_goal",
			description: "Rewrite or pause one of your goals, by its goal_id. goal is the whole new paragraph. state is active or paused." + result,
			props: []toolProp{strProp("goal_id", 1, 64, true), strProp("goal", 0, botGoalMaxChars, false),
				{name: "state", typ: "string", enum: []string{"active", "paused"}}},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				id, err := owned(ctx, args)
				if err != nil {
					return botJSON(nil, err)
				}
				state, text := stringArg(args, "state"), jsTrim(stringArg(args, "goal"))
				err = pgx.BeginFunc(ctx, a.DB, func(tx pgx.Tx) error {
					if text != "" {
						if _, err := tx.Exec(ctx, `insert into bot_goal_progress (org_id, goal_id, text, moved)
							select org_id, id, 'The goal was rewritten. Before: ' || text, true from bot_goal where id = $1::uuid and text <> $2`, id, text); err != nil {
							return err
						}
					}
					_, err := tx.Exec(ctx, `update bot_goal set text = coalesce(nullif($3, ''), text),
							state = coalesce(nullif($4, ''), state),
							paused_reason = case $4 when 'active' then '' when 'paused' then 'person' else paused_reason end,
							updated_at = now()
						where bot_id = $1::uuid and id = $2::uuid`, botID, id, text, pick(state == "active" || state == "paused", state, ""))
					return err
				})
				return botJSON(map[string]any{"goal_id": id}, err)
			}},
		{server: "neko_bot", name: "end_goal",
			description: "End one of your goals, by its goal_id. result is met or dropped. note says why." + result,
			props: []toolProp{strProp("goal_id", 1, 64, true), {name: "result", typ: "string", enum: []string{"met", "dropped"}, required: true},
				strProp("note", 0, botGoalNoteMaxChars, false)},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				id, err := owned(ctx, args)
				if err != nil {
					return botJSON(nil, err)
				}
				outcome := pick(stringArg(args, "result") == "dropped", "Dropped", "Met")
				if note := jsTrim(stringArg(args, "note")); note != "" {
					outcome += ": " + note
				}
				err = pgx.BeginFunc(ctx, a.DB, func(tx pgx.Tx) error {
					if _, err := tx.Exec(ctx, `insert into bot_goal_progress (org_id, goal_id, text, moved) values ($1, $2::uuid, $3, true)`, orgID, id, outcome); err != nil {
						return err
					}
					_, err := tx.Exec(ctx, `update bot_goal set state = 'done', ended_as = $2, paused_reason = '', updated_at = now() where id = $1::uuid`,
						id, pick(stringArg(args, "result") == "dropped", "dropped", "met"))
					return err
				})
				return botJSON(map[string]any{"ended": true}, err)
			}},
		{server: "neko_bot", name: "record_progress",
			description: "Write a note of your work on a goal: what you found and what you did. value is the measure of the goal now, as a number. moved is true when the state changed or you took a step." + result,
			props: []toolProp{strProp("goal_id", 1, 64, true), strProp("note", 1, botGoalNoteMaxChars, true), {name: "moved", typ: "boolean", required: true},
				{name: "value", typ: "number"}},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				id, err := owned(ctx, args)
				if err != nil {
					return botJSON(nil, err)
				}
				note := jsTrim(stringArg(args, "note"))
				if note == "" {
					return botJSON(nil, doorRefusal("note must say what you found"))
				}
				moved, _ := args.vals["moved"].(bool)
				var value *float64
				if v, ok := args.vals["value"].(float64); ok {
					value = &v
				}
				_, err = a.DB.Exec(ctx, `insert into bot_goal_progress (org_id, goal_id, text, moved, value) values ($1, $2::uuid, $3, $4, $5)`, orgID, id, note, moved, value)
				return botJSON(map[string]any{"recorded": true}, err)
			}},
		{server: "neko_bot", name: "ask_authority",
			description: "Ask your person for standing authority for a goal with a form in this chat. authority says in plain words what you want to do with no question each time." + result,
			props:       []toolProp{strProp("goal_id", 1, 64, true), strProp("authority", 1, botRuleMaxChars, true)},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				id, err := owned(ctx, args)
				if err != nil {
					return botJSON(nil, err)
				}
				text := jsTrim(stringArg(args, "authority"))
				if text == "" {
					return botJSON(nil, doorRefusal("authority must say what you want to do"))
				}
				if in.Emit == nil {
					return botJSON(nil, doorRefusal("this turn has no chat that can show a form"))
				}
				var requestID, goal, name, owner string
				err = a.DB.QueryRow(ctx, `with r as (insert into bot_authority_request (org_id, bot_id, goal_id, text) values ($1, $2::uuid, $3::uuid, $4) returning id)
					select r.id::text, g.text, b.name, b.owner_user_id from r, bot_goal g join bot b on b.id = g.bot_id where g.id = $3::uuid`,
					orgID, botID, id, text).Scan(&requestID, &goal, &name, &owner)
				if err != nil {
					return toolResult{}, err
				}
				if err := in.Emit(ctx, jsObjOf("type", "authority_request", "id", requestID, "bot_id", botID, "bot", name, "goal", goal,
					"authority", text, "user_id", owner)); err != nil {
					return toolResult{}, err
				}
				return botJSON(map[string]any{"shown": true}, nil)
			}},
	}
}

// botGoalPatch is PATCH /api/v1/bots/{botId}/goals/{goalId}: the person
// pauses or resumes a goal, sets its level, or rewrites its text. botGoalDelete is its DELETE.
func (a *API) botGoalPatch(w http.ResponseWriter, r *http.Request) {
	a.botGoalWrite(w, r, func(ctx context.Context, botID, id string) (bool, error) {
		body, _ := readBody(r)
		touched := false
		var err error
		if v, ok := field(body, "enabled"); ok {
			enabled, isBool := v.(bool)
			if !isBool {
				return false, errBadEnabled
			}
			touched = true
			if enabled {
				_, err = a.DB.Exec(ctx, `update bot_goal set state = 'active', paused_reason = '', updated_at = now()
					where bot_id = $1::uuid and id = $2::uuid and state = 'paused'`, botID, id)
			} else {
				_, err = a.DB.Exec(ctx, `update bot_goal set state = 'paused', paused_reason = 'person', updated_at = now()
					where bot_id = $1::uuid and id = $2::uuid and state = 'active'`, botID, id)
			}
			if err != nil {
				return false, err
			}
		}
		if v, ok := field(body, "level"); ok {
			level, _ := v.(float64)
			if level != 2 && level != 3 {
				return false, errBadEnabled
			}
			touched = true
			if _, err = a.DB.Exec(ctx, `update bot_goal set level = $3, updated_at = now() where bot_id = $1::uuid and id = $2::uuid and state in ('active', 'paused')`,
				botID, id, int(level)); err != nil {
				return false, err
			}
		}
		if v, ok := field(body, "text"); ok {
			raw, _ := v.(string)
			text := jsTrim(raw)
			if text == "" || utf8.RuneCountInString(text) > botGoalMaxChars {
				return false, errBadEnabled
			}
			touched = true
			if err = pgx.BeginFunc(ctx, a.DB, func(tx pgx.Tx) error {
				var before string
				err := tx.QueryRow(ctx, `select text from bot_goal where bot_id = $1::uuid and id = $2::uuid
					and state in ('active', 'paused') for update`, botID, id).Scan(&before)
				if errors.Is(err, pgx.ErrNoRows) || (err == nil && before == text) {
					return nil
				}
				if err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `insert into bot_goal_progress (org_id, goal_id, text, moved)
					select org_id, id, 'The goal was rewritten. Before: ' || text, true from bot_goal where id = $1::uuid`, id); err != nil {
					return err
				}
				_, err = tx.Exec(ctx, `update bot_goal set text = $3, updated_at = now() where bot_id = $1::uuid and id = $2::uuid`, botID, id, text)
				return err
			}); err != nil {
				return false, err
			}
		}
		if !touched {
			return false, errBadEnabled
		}
		var found bool
		err = a.DB.QueryRow(ctx, `select exists (select 1 from bot_goal where bot_id = $1::uuid and id = $2::uuid and state in ('active', 'paused'))`, botID, id).Scan(&found)
		return found, err
	})
}

func (a *API) botGoalDelete(w http.ResponseWriter, r *http.Request) {
	a.botGoalWrite(w, r, func(ctx context.Context, botID, id string) (bool, error) {
		tag, err := a.DB.Exec(ctx, `delete from bot_goal where bot_id = $1::uuid and id = $2::uuid`, botID, id)
		return err == nil && tag.RowsAffected() > 0, err
	})
}

func (a *API) botGoalWrite(w http.ResponseWriter, r *http.Request, write func(ctx context.Context, botID, id string) (bool, error)) {
	act, ok := a.botActor(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	b, err := a.ownBot(ctx, act, r.PathValue("botId"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	id := r.PathValue("goalId")
	if b == nil || !isUUID(id) {
		sendError(w, http.StatusNotFound, "not found")
		return
	}
	found, err := write(ctx, b.id, id)
	switch {
	case errors.Is(err, errBadEnabled):
		sendError(w, http.StatusBadRequest, "Send enabled as true or false, level as 2 or 3, or text of 1 to 1000 characters.")
	case err != nil:
		a.fail(w, r, err)
	case !found:
		sendError(w, http.StatusNotFound, "not found")
	default:
		sendJSON(w, http.StatusOK, map[string]any{"ok": true})
	}
}

// botAuthority is GET /api/v1/bots/{botId}/authority/{requestId}: the state
// of a request for authority. Its POST is the answer of the person: allow
// saves the authority as a go_ahead rule and sets the goal to level 3.
func (a *API) botAuthority(w http.ResponseWriter, r *http.Request) {
	act, ok := a.botActor(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	b, err := a.ownBot(ctx, act, r.PathValue("botId"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	id := r.PathValue("requestId")
	if b == nil || !isUUID(id) {
		sendError(w, http.StatusNotFound, "not found")
		return
	}
	if r.Method == http.MethodGet {
		var state string
		err := a.DB.QueryRow(ctx, `select state from bot_authority_request where bot_id = $1::uuid and id = $2::uuid`, b.id, id).Scan(&state)
		if errors.Is(err, pgx.ErrNoRows) {
			sendError(w, http.StatusNotFound, "not found")
			return
		}
		if err != nil {
			a.fail(w, r, err)
			return
		}
		sendJSON(w, http.StatusOK, map[string]any{"state": state})
		return
	}
	body, _ := readBody(r)
	v, _ := field(body, "allow")
	allow, isBool := v.(bool)
	if !isBool {
		sendError(w, http.StatusBadRequest, "Send allow as true or false.")
		return
	}
	state := ""
	err = pgx.BeginFunc(ctx, a.DB, func(tx pgx.Tx) error {
		var goalID, text string
		err := tx.QueryRow(ctx, `update bot_authority_request set state = $3, decided_at = now()
			where bot_id = $1::uuid and id = $2::uuid and state = 'pending' returning goal_id::text, text`,
			b.id, id, pick(allow, "allowed", "declined")).Scan(&goalID, &text)
		if errors.Is(err, pgx.ErrNoRows) {
			return noRows(tx.QueryRow(ctx, `select state from bot_authority_request where bot_id = $1::uuid and id = $2::uuid`, b.id, id).Scan(&state))
		}
		if err != nil {
			return err
		}
		state = pick(allow, "allowed", "declined")
		note := pick(allow, "The answer is yes. You may do this from now on with no question each time: ", "The answer is no. Keep asking before you do this: ") + text
		var inboxID string
		if err := tx.QueryRow(ctx, `insert into bot_inbox (org_id, bot_id, note, note_from) values ($1, $2::uuid, $3, 'the go-ahead form in your chat')
			returning id::text`, act.OrgID, b.id, note).Scan(&inboxID); err != nil {
			return err
		}
		if a.Jobs != nil {
			if err := a.Jobs.BotWake(ctx, tx, jobs.BotWakeArgs{OrgID: act.OrgID, BotID: b.id, InboxID: inboxID}); err != nil {
				return err
			}
		}
		if !allow {
			return nil
		}
		if _, err := tx.Exec(ctx, `insert into bot_rule (org_id, bot_id, kind, text) select $1, $2::uuid, 'go_ahead', $3
			where not exists (select 1 from bot_rule where bot_id = $2::uuid and kind = 'go_ahead' and lower(text) = lower($3))`,
			act.OrgID, b.id, text); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `update bot_goal set level = 3, updated_at = now() where id = $1::uuid and state in ('active', 'paused')`, goalID)
		return err
	})
	switch {
	case err != nil:
		a.fail(w, r, err)
	case state == "":
		sendError(w, http.StatusNotFound, "not found")
	default:
		sendJSON(w, http.StatusOK, map[string]any{"state": state})
	}
}
