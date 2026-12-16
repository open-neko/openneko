package webfront

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/open-neko/neko/apps/openneko/internal/jobs"
)

// A routine wakes a bot at the times of a cron expression, with an
// instruction that its person gave.

const (
	botMaxRoutines     = 20
	botRoutineMaxChars = 1000
	botRoutineMinGap   = 15 * time.Minute
)

type botTimed struct {
	ID          string  `json:"id"`
	Schedule    string  `json:"schedule"`
	Cron        string  `json:"cron"`
	Timezone    string  `json:"timezone"`
	Instruction string  `json:"instruction"`
	Enabled     bool    `json:"enabled"`
	Once        bool    `json:"once"`
	NextAt      *string `json:"nextAt"`
}

func (a *API) botTimedList(ctx context.Context, botID string) ([]botTimed, error) {
	rows, err := a.DB.Query(ctx, `select id::text, cron, timezone, instruction, enabled, once, next_fire_at from bot_routine
		where bot_id = $1::uuid order by created_at, id`, botID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (botTimed, error) {
		var c botTimed
		var next *time.Time
		if err := row.Scan(&c.ID, &c.Cron, &c.Timezone, &c.Instruction, &c.Enabled, &c.Once, &next); err != nil {
			return c, err
		}
		c.Schedule = describeSchedule(&c.Cron, c.Timezone, true)
		if c.Once {
			c.Schedule += ", one time"
		}
		if c.Enabled {
			c.NextAt = optJSTime(next)
		}
		return c, nil
	})
}

// routineTimes checks a cron expression and its time zone, and gives the
// first fire after now.
func routineTimes(cron, timezone string, now time.Time) (time.Time, error) {
	first, err := NextWorkflowFireAt(cron, timezone, now)
	if err != nil {
		return time.Time{}, doorRefusal("cron must have five fields (minute hour day month weekday) and timezone must be an IANA name such as Europe/Berlin")
	}
	second, err := NextWorkflowFireAt(cron, timezone, first)
	if err == nil && !second.IsZero() && second.Sub(first) < botRoutineMinGap {
		return time.Time{}, doorRefusal("a routine can run each 15 minutes at most")
	}
	return first, nil
}

func (a *API) botRoutineTools(in agentCoreInput) []toolDef {
	botID, orgID := in.Bot.BotID, in.OrgID
	const result = " The result's content[0] is JSON text; read it with JSON.parse."
	clean := func(args *jsObj, name string) string {
		return strings.Join(strings.FieldsFunc(stringArg(args, name), isJSSpace), " ")
	}
	return []toolDef{
		{server: "neko_bot", name: "add_routine",
			description: "Add a routine: at each time of the cron expression you wake and follow the instruction. cron has five fields: minute hour day month weekday. timezone is an IANA name. For work at one time only, set repeat to once." + result,
			props: []toolProp{strProp("cron", 1, 120, true), strProp("timezone", 1, 64, true), strProp("instruction", 1, botRoutineMaxChars, true),
				{name: "repeat", typ: "string", enum: []string{"always", "once"}}},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				cron, timezone, instruction := clean(args, "cron"), jsTrim(stringArg(args, "timezone")), jsTrim(stringArg(args, "instruction"))
				if instruction == "" {
					return botJSON(nil, doorRefusal("instruction must say the work"))
				}
				next, err := routineTimes(cron, timezone, time.Now())
				if err != nil {
					return botJSON(nil, err)
				}
				var count int
				if err := a.DB.QueryRow(ctx, `select count(*) from bot_routine where bot_id = $1::uuid`, botID).Scan(&count); err != nil {
					return toolResult{}, err
				}
				if count >= botMaxRoutines {
					return botJSON(nil, doorRefusal("you hold the most routines that a bot can hold; remove one first"))
				}
				var id string
				err = a.DB.QueryRow(ctx, `insert into bot_routine (org_id, bot_id, cron, timezone, instruction, next_fire_at, once)
					values ($1, $2::uuid, $3, $4, $5, $6, $7) returning id::text`, orgID, botID, cron, timezone, instruction, next,
					stringArg(args, "repeat") == "once").Scan(&id)
				return botJSON(map[string]any{"routine_id": id, "next_run": jsTime(next)}, err)
			}},
		{server: "neko_bot", name: "change_routine",
			description: "Change one of your routines, by its routine_id. Send only the fields that change. state is active or paused." + result,
			props: []toolProp{strProp("routine_id", 1, 64, true), strProp("cron", 0, 120, false), strProp("timezone", 0, 64, false),
				strProp("instruction", 0, botRoutineMaxChars, false), {name: "state", typ: "string", enum: []string{"active", "paused"}}},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				id := jsTrim(stringArg(args, "routine_id"))
				if !isUUID(id) {
					return botJSON(nil, doorRefusal("no such routine"))
				}
				var cron, timezone, instruction string
				var enabled bool
				err := a.DB.QueryRow(ctx, `select cron, timezone, instruction, enabled from bot_routine where bot_id = $1::uuid and id = $2::uuid`,
					botID, id).Scan(&cron, &timezone, &instruction, &enabled)
				if errors.Is(err, pgx.ErrNoRows) {
					return botJSON(nil, doorRefusal("no such routine"))
				}
				if err != nil {
					return toolResult{}, err
				}
				if v := clean(args, "cron"); v != "" {
					cron = v
				}
				if v := jsTrim(stringArg(args, "timezone")); v != "" {
					timezone = v
				}
				if v := jsTrim(stringArg(args, "instruction")); v != "" {
					instruction = v
				}
				switch stringArg(args, "state") {
				case "active":
					enabled = true
				case "paused":
					enabled = false
				}
				next, err := routineTimes(cron, timezone, time.Now())
				if err != nil {
					return botJSON(nil, err)
				}
				_, err = a.DB.Exec(ctx, `update bot_routine set cron = $3, timezone = $4, instruction = $5, enabled = $6, next_fire_at = $7,
					updated_at = now() where bot_id = $1::uuid and id = $2::uuid`, botID, id, cron, timezone, instruction, enabled, next)
				out := map[string]any{"routine_id": id, "state": pick(enabled, "active", "paused")}
				if enabled {
					out["next_run"] = jsTime(next)
				}
				return botJSON(out, err)
			}},
		{server: "neko_bot", name: "remove_routine",
			description: "Remove one of your routines, by its routine_id." + result,
			props:       []toolProp{strProp("routine_id", 1, 64, true)},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				id := jsTrim(stringArg(args, "routine_id"))
				if !isUUID(id) {
					return botJSON(nil, doorRefusal("no such routine"))
				}
				tag, err := a.DB.Exec(ctx, `delete from bot_routine where bot_id = $1::uuid and id = $2::uuid`, botID, id)
				if err == nil && tag.RowsAffected() == 0 {
					err = doorRefusal("no such routine")
				}
				return botJSON(map[string]any{"removed": true}, err)
			}},
	}
}

func botTimedLines(list []botTimed) string {
	lines := make([]string, len(list))
	for i, c := range list {
		lines[i] = "- " + c.Cron + " (" + c.Timezone + ")" + pick(c.Enabled, "", ", paused") + pick(c.Once, ", one time", "") + ": " + c.Instruction + " (routine_id " + c.ID + ")"
	}
	return strings.Join(lines, "\n")
}

// fireDueBotRoutines queues one wake for each routine whose time came, and
// sets its next time. A routine that missed several times fires once.
func (a *API) fireDueBotRoutines(ctx context.Context, now time.Time) (int, error) {
	if a.Jobs == nil {
		return 0, nil
	}
	fired := 0
	err := pgx.BeginFunc(ctx, a.DB, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `select id::text, org_id, bot_id::text, cron, timezone, next_fire_at, once from bot_routine
			where enabled and next_fire_at <= $1 order by next_fire_at limit 100 for update skip locked`, now)
		if err != nil {
			return err
		}
		type due struct {
			id, orgID, botID, cron, timezone string
			at                               time.Time
			once                             bool
		}
		list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (due, error) {
			var d due
			return d, row.Scan(&d.id, &d.orgID, &d.botID, &d.cron, &d.timezone, &d.at, &d.once)
		})
		if err != nil {
			return err
		}
		for _, d := range list {
			next, err := NextWorkflowFireAt(d.cron, d.timezone, now)
			if err != nil {
				log.Printf("[bot-routine] routine %s has a schedule that does not parse; paused: %v", d.id, err)
				if _, err := tx.Exec(ctx, `update bot_routine set enabled = false, updated_at = now() where id = $1::uuid`, d.id); err != nil {
					return err
				}
				continue
			}
			if err := a.Jobs.BotWake(ctx, tx, jobs.BotWakeArgs{OrgID: d.orgID, BotID: d.botID, RoutineID: d.id, FireAt: jsTime(d.at)}); err != nil {
				return err
			}
			var nextAt *time.Time
			if !d.once {
				nextAt = &next
			}
			if _, err := tx.Exec(ctx, `update bot_routine set next_fire_at = $2, last_fired_at = $3 where id = $1::uuid`, d.id, nextAt, now); err != nil {
				return err
			}
			fired++
		}
		return nil
	})
	return fired, err
}

// botTimedPatch is PATCH /api/v1/bots/{botId}/schedules/{routineId}: pause or
// resume. botTimedDelete is its DELETE.
func (a *API) botTimedPatch(w http.ResponseWriter, r *http.Request) {
	a.botTimedWrite(w, r, func(ctx context.Context, botID, id string) (bool, error) {
		body, _ := readBody(r)
		v, _ := field(body, "enabled")
		enabled, isBool := v.(bool)
		if !isBool {
			return false, errBadEnabled
		}
		var cron, timezone string
		err := a.DB.QueryRow(ctx, `select cron, timezone from bot_routine where bot_id = $1::uuid and id = $2::uuid`, botID, id).Scan(&cron, &timezone)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		next, err := NextWorkflowFireAt(cron, timezone, time.Now())
		if err != nil {
			return false, errBadEnabled
		}
		_, err = a.DB.Exec(ctx, `update bot_routine set enabled = $3, next_fire_at = $4, updated_at = now()
			where bot_id = $1::uuid and id = $2::uuid`, botID, id, enabled, next)
		return true, err
	})
}

func (a *API) botTimedDelete(w http.ResponseWriter, r *http.Request) {
	a.botTimedWrite(w, r, func(ctx context.Context, botID, id string) (bool, error) {
		tag, err := a.DB.Exec(ctx, `delete from bot_routine where bot_id = $1::uuid and id = $2::uuid`, botID, id)
		return err == nil && tag.RowsAffected() > 0, err
	})
}

var errBadEnabled = errors.New("bad enabled")

func (a *API) botTimedWrite(w http.ResponseWriter, r *http.Request, write func(ctx context.Context, botID, id string) (bool, error)) {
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
	id := r.PathValue("routineId")
	if b == nil || !isUUID(id) {
		sendError(w, http.StatusNotFound, "not found")
		return
	}
	found, err := write(ctx, b.id, id)
	switch {
	case errors.Is(err, errBadEnabled):
		sendError(w, http.StatusBadRequest, "Send enabled as true or false.")
	case err != nil:
		a.fail(w, r, err)
	case !found:
		sendError(w, http.StatusNotFound, "not found")
	default:
		sendJSON(w, http.StatusOK, map[string]any{"ok": true})
	}
}
