package webfront

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/open-neko/neko/apps/openneko/internal/jobs"
)

// A goal is one paragraph: an outcome that a bot reaches or keeps for its
// person, with the measure and the approach. The bot rewrites it as it
// learns. The bot wakes for each check of a goal with no message, finds the
// state, takes the next step, and sets the time of the next check. A goal starts at level 2: the bot asks before each
// action. Only the person raises a goal to level 3, where the bot acts
// when a go_ahead rule covers the action.

const (
	botMaxGoals         = 10
	botGoalMaxChars     = 1000
	botGoalNoteMaxChars = 600
	botGoalMinGap       = 15 * time.Minute
	botGoalMaxGap       = 30 * 24 * time.Hour
	botGoalDefaultGap   = 24 * time.Hour
	// botGoalDailyChecks is the most checks of one goal in 24 hours.
	botGoalDailyChecks = 8
	// botGoalSameChecks is the number of checks in a row with nothing new
	// and no step taken that pauses a goal.
	botGoalSameChecks  = 5
	botGoalShownNotes  = 3
	botGoalPromptNotes = 6
)

type botGoalNote struct {
	Text  string   `json:"text"`
	Moved bool     `json:"moved"`
	Value *float64 `json:"value"`
	At    string   `json:"at"`
}

type botGoal struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	// Rhythm says the set times of the checks in words, or "".
	Rhythm       string        `json:"rhythm"`
	Level        int           `json:"level"`
	State        string        `json:"state"`
	PausedReason string        `json:"pausedReason"`
	NextAt       *string       `json:"nextAt"`
	Progress     []botGoalNote `json:"progress"`
}

// botGoals gives the goals of a bot that are not done, each with its newest
// progress notes.
func (a *API) botGoals(ctx context.Context, botID string, notes int) ([]botGoal, error) {
	rows, err := a.DB.Query(ctx, `select id::text, text, cron, timezone, level, state, paused_reason, next_check_at from bot_goal
		where bot_id = $1::uuid and state in ('active', 'paused') order by created_at, id`, botID)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (botGoal, error) {
		g := botGoal{Progress: []botGoalNote{}}
		var next *time.Time
		var cron, timezone string
		if err := row.Scan(&g.ID, &g.Text, &cron, &timezone, &g.Level, &g.State, &g.PausedReason, &next); err != nil {
			return g, err
		}
		if cron != "" {
			g.Rhythm = describeSchedule(&cron, timezone, true)
		}
		if g.State == "active" {
			g.NextAt = optJSTime(next)
		}
		return g, nil
	})
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].Progress, err = a.botGoalNotes(ctx, list[i].ID, notes); err != nil {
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

func botGoalLines(list []botGoal) string {
	lines := make([]string, len(list))
	for i, g := range list {
		state := ""
		if g.State == "paused" {
			state = ", paused"
		}
		lines[i] = fmt.Sprintf("- %s (goal_id %s%s%s)", g.Text, g.ID, pick(g.Rhythm == "", "", ", checks "+g.Rhythm), state)
	}
	return strings.Join(lines, "\n")
}

// botGoalWakeText is the goal as the bot reads it in a check.
func botGoalWakeText(g botGoal, person string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Goal: %s\n", g.Text)
	fmt.Fprintf(&b, "goal_id: %s\n%s\n", g.ID, botGoalLevelLine(g.Level, person))
	if g.State == "paused" && g.PausedReason == "no_progress" {
		fmt.Fprintf(&b, "This goal is now paused: %d checks in a row found nothing new and took no step. Tell %s what blocks the goal and ask what they want.\n", botGoalSameChecks, person)
	}
	fmt.Fprintf(&b, "Rhythm of your checks: %s\n", orDefault(g.Rhythm, "none set; you look again one day after each check"))
	if len(g.Progress) == 0 && g.State == "active" {
		fmt.Fprintf(&b, "This is the first check of this goal. Tell %s in natural words what the state is now and that you took this goal on. Then suggest a rhythm for your checks as a question, such as each morning at 9.\n", person)
	}
	if len(g.Progress) > 0 {
		b.WriteString("\nYour newest notes of earlier checks, newest first:\n")
		for _, n := range g.Progress {
			measure := ""
			if n.Value != nil {
				measure = " (measure " + jsNumberString(*n.Value) + ")"
			}
			fmt.Fprintf(&b, "- %s: %s%s\n", n.At, n.Text, measure)
		}
	}
	return jsTrim(b.String())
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
			description: "Take on an outcome for your person as a goal. goal is one short paragraph: the outcome to reach or to keep, how you measure it, and your approach now." + result,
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
				next := time.Now().Add(botGoalDefaultGap)
				var id string
				err := a.DB.QueryRow(ctx, `with answered as (delete from bot_goal where bot_id = $2::uuid and state = 'offered')
					insert into bot_goal (org_id, bot_id, text, next_check_at) values ($1, $2::uuid, $3, $4)
					returning id::text`, orgID, botID, text, next).Scan(&id)
				return botJSON(map[string]any{"goal_id": id, "next_check": jsTime(next)}, err)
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
							same_checks = case when $4 = 'active' or $3 <> '' then 0 else same_checks end,
							next_check_at = case when $4 = 'active' and state <> 'active' then now() + interval '15 minutes' else next_check_at end,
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
					_, err := tx.Exec(ctx, `update bot_goal set state = 'done', ended_as = $2, paused_reason = '', next_check_at = null, updated_at = now() where id = $1::uuid`,
						id, pick(stringArg(args, "result") == "dropped", "dropped", "met"))
					return err
				})
				return botJSON(map[string]any{"ended": true}, err)
			}},
		{server: "neko_bot", name: "record_progress",
			description: "Write the note of one check of a goal: what you found and what you did. value is the measure of the goal now, as a number. moved is true when the state changed or you took a step." + result,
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
				err = pgx.BeginFunc(ctx, a.DB, func(tx pgx.Tx) error {
					if _, err := tx.Exec(ctx, `insert into bot_goal_progress (org_id, goal_id, text, moved, value) values ($1, $2::uuid, $3, $4, $5)`, orgID, id, note, moved, value); err != nil {
						return err
					}
					if !moved {
						return nil
					}
					_, err := tx.Exec(ctx, `update bot_goal set same_checks = 0, updated_at = now() where id = $1::uuid`, id)
					return err
				})
				return botJSON(map[string]any{"recorded": true}, err)
			}},
		{server: "neko_bot", name: "set_check_rhythm",
			description: "Set the times of the checks of a goal that you agreed with your person, as a cron expression with five fields (minute hour day month weekday) and an IANA time zone." + result,
			props:       []toolProp{strProp("goal_id", 1, 64, true), strProp("cron", 1, 120, true), strProp("timezone", 1, 64, true)},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				id, err := owned(ctx, args)
				if err != nil {
					return botJSON(nil, err)
				}
				cron, timezone := strings.Join(strings.FieldsFunc(stringArg(args, "cron"), isJSSpace), " "), jsTrim(stringArg(args, "timezone"))
				next, err := routineTimes(cron, timezone, time.Now())
				if err != nil {
					return botJSON(nil, err)
				}
				_, err = a.DB.Exec(ctx, `update bot_goal set cron = $2, timezone = $3, next_check_at = case when state = 'active' then $4 else next_check_at end,
					updated_at = now() where id = $1::uuid`, id, cron, timezone, next)
				return botJSON(map[string]any{"next_check": jsTime(next)}, err)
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
		{server: "neko_bot", name: "set_next_check",
			description: "Set the time of the next check of a goal, in minutes from now. The least is 15 minutes and the most is 30 days." + result,
			props:       []toolProp{strProp("goal_id", 1, 64, true), intProp("minutes", 15, 43200, true)},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				id, err := owned(ctx, args)
				if err != nil {
					return botJSON(nil, err)
				}
				var minutes float64
				switch v := args.vals["minutes"].(type) {
				case float64:
					minutes = v
				case int:
					minutes = float64(v)
				case int64:
					minutes = float64(v)
				}
				gap := min(max(time.Duration(minutes*float64(time.Minute)), botGoalMinGap), botGoalMaxGap)
				next := time.Now().Add(gap)
				_, err = a.DB.Exec(ctx, `update bot_goal set next_check_at = $2, updated_at = now() where id = $1::uuid and state = 'active'`, id, next)
				return botJSON(map[string]any{"next_check": jsTime(next)}, err)
			}},
	}
}

// fireDueBotGoals queues one wake for each goal whose check time came. The
// next check defaults to one day later, and the bot sets a nearer or later
// time in its turn. A goal that had the most checks of a day waits. A goal
// whose checks found no change botGoalSameChecks times in a row gets one
// last wake and pauses.
func (a *API) fireDueBotGoals(ctx context.Context, now time.Time) (int, error) {
	if a.Jobs == nil {
		return 0, nil
	}
	fired := 0
	err := pgx.BeginFunc(ctx, a.DB, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `select g.id::text, g.org_id, g.bot_id::text, g.next_check_at, g.same_checks, g.cron, g.timezone,
				(select count(*) from work_run r where r.org_id = g.org_id and r.client_request_id like 'goal-' || g.id::text || '-%'
					and r.created_at > $1::timestamptz - interval '24 hours')
			from bot_goal g where g.state = 'active' and g.next_check_at <= $1 order by g.next_check_at limit 100 for update of g skip locked`, now)
		if err != nil {
			return err
		}
		type due struct {
			id, orgID, botID string
			cron, timezone   string
			at               time.Time
			same, today      int
		}
		list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (due, error) {
			var d due
			return d, row.Scan(&d.id, &d.orgID, &d.botID, &d.at, &d.same, &d.cron, &d.timezone, &d.today)
		})
		if err != nil {
			return err
		}
		for _, d := range list {
			if d.today >= botGoalDailyChecks {
				if _, err := tx.Exec(ctx, `update bot_goal set next_check_at = $2 where id = $1::uuid`, d.id, now.Add(time.Hour)); err != nil {
					return err
				}
				continue
			}
			if err := a.Jobs.BotWake(ctx, tx, jobs.BotWakeArgs{OrgID: d.orgID, BotID: d.botID, GoalID: d.id, FireAt: jsTime(d.at)}); err != nil {
				return err
			}
			if d.same+1 >= botGoalSameChecks {
				log.Printf("[bot-goal] goal %s paused: %d checks found no change", d.id, d.same+1)
				_, err = tx.Exec(ctx, `update bot_goal set state = 'paused', paused_reason = 'no_progress', same_checks = 0, next_check_at = null,
					last_check_at = $2, updated_at = now() where id = $1::uuid`, d.id, now)
			} else {
				_, err = tx.Exec(ctx, `update bot_goal set same_checks = same_checks + 1, next_check_at = $3, last_check_at = $2 where id = $1::uuid`,
					d.id, now, botGoalNext(d.cron, d.timezone, now))
			}
			if err != nil {
				return err
			}
			fired++
		}
		return nil
	})
	return fired, err
}

// botGoalNext gives the next check of a goal: the next time of its rhythm,
// or one day later.
func botGoalNext(cron, timezone string, now time.Time) time.Time {
	if cron != "" {
		if next, err := NextWorkflowFireAt(cron, timezone, now); err == nil && !next.IsZero() {
			return next
		}
	}
	return now.Add(botGoalDefaultGap)
}

// botGoalForWake reads a goal for its check. A goal that the person paused
// or that ended gives no wake.
func (a *API) botGoalForWake(ctx context.Context, botID, goalID string) (*botGoal, error) {
	g := botGoal{ID: goalID}
	var cron, timezone string
	err := a.DB.QueryRow(ctx, `select text, cron, timezone, level, state, paused_reason from bot_goal
		where bot_id = $1::uuid and id = $2::uuid and (state = 'active' or (state = 'paused' and paused_reason = 'no_progress'))`,
		botID, goalID).Scan(&g.Text, &cron, &timezone, &g.Level, &g.State, &g.PausedReason)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if cron != "" {
		g.Rhythm = describeSchedule(&cron, timezone, true)
	}
	g.Progress, err = a.botGoalNotes(ctx, goalID, botGoalPromptNotes)
	return &g, err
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
				_, err = a.DB.Exec(ctx, `update bot_goal set state = 'active', paused_reason = '', same_checks = 0,
					next_check_at = now() + interval '15 minutes', updated_at = now()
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
				_, err = tx.Exec(ctx, `update bot_goal set text = $3, same_checks = 0, updated_at = now(),
						next_check_at = case when state = 'active' then least(next_check_at, now() + interval '15 minutes') else next_check_at end
					where bot_id = $1::uuid and id = $2::uuid`, botID, id, text)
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
