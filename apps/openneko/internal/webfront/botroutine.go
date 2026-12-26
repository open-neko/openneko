package webfront

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// A routine is a workflow that a bot holds. Its run is a turn of that bot,
// in the chat of that bot.

const (
	botMaxRoutines   = 20
	botRoutineMinGap = 15 * time.Minute
)

type heldRoutine struct {
	ID, Name, Schedule string
	// Does says what the routine does: its description, or its first step.
	Does          string
	Enabled, Once bool
}

// routineSchedule says in words what starts a routine.
func routineSchedule(cron *string, timezone string, cronEnabled bool, cadence *int, source *string) string {
	switch {
	case cadence != nil:
		return "Checks every " + everyLabel(*cadence)
	case source != nil && *source == "source_change":
		return "On each change in the data"
	case source != nil && *source == "workflow_output":
		return "On each new result of other work"
	case source != nil:
		return "On each " + sourceSeparators.ReplaceAllString(*source, " ")
	}
	return describeSchedule(cron, timezone, cronEnabled)
}

const routineStarts = `(select cadence_seconds from watcher where org_id = w.org_id and workflow_id = w.id and enabled limit 1),
	(select source_kind from subscription where org_id = w.org_id and workflow_id = w.id and enabled limit 1)`

func (a *API) heldRoutines(ctx context.Context, orgID, botID string) ([]heldRoutine, error) {
	rows, err := a.DB.Query(ctx, `select w.id::text, w.name, w.cron, w.cron_timezone, w.cron_enabled, w.enabled, w.once,
		coalesce(nullif(btrim(w.description), ''), w.steps->0->>'description', ''), `+routineStarts+`
		from workflow_definition w where w.org_id = $1 and w.bot_id = $2::uuid and w.status <> 'done' order by w.created_at, w.id`, orgID, botID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (heldRoutine, error) {
		var h heldRoutine
		var cron, source *string
		var timezone string
		var cronEnabled bool
		var cadence *int
		err := row.Scan(&h.ID, &h.Name, &cron, &timezone, &cronEnabled, &h.Enabled, &h.Once, &h.Does, &cadence, &source)
		h.Schedule = routineSchedule(cron, timezone, cronEnabled, cadence, source)
		return h, err
	})
}

func heldRoutineLines(list []heldRoutine) string {
	lines := make([]string, len(list))
	for i, h := range list {
		lines[i] = "- " + h.Name + " (" + h.Schedule + pick(h.Enabled, "", ", paused") + pick(h.Once, ", one time", "") + ", workflow id " + h.ID + ")"
		if does := jsTrim(h.Does); does != "" {
			lines[i] += "\n  What it does: " + truncateUTF16Units(strings.Join(strings.Fields(does), " "), 300)
		}
	}
	return strings.Join(lines, "\n")
}

// routineTimes checks a cron expression and its time zone, and gives the
// first time after now. It refuses a schedule that wakes a bot more often
// than each 15 minutes.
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

var errBadEnabled = errors.New("bad enabled")

// routineBot gives the bot that holds a workflow, with the chat of that bot.
// It gives nil for a workflow that no bot holds.
func (a *API) routineBot(ctx context.Context, orgID string, botID *string) (*threadBot, string, error) {
	if botID == nil {
		return nil, "", nil
	}
	var b threadBot
	var threadID *string
	err := noRows(a.DB.QueryRow(ctx, `select id::text, name, instructions, thread_id::text from bot where org_id = $1 and id = $2::uuid`,
		orgID, *botID).Scan(&b.ID, &b.Name, &b.Instructions, &threadID))
	if err != nil || b.ID == "" || threadID == nil {
		return nil, "", err
	}
	return &b, *threadID, nil
}

// routineHolder is the part of a workflow prompt that says for which bot the
// run works. It is "" for a workflow that no bot holds.
func (a *API) routineHolder(ctx context.Context, wf workflowRecord, userID string) (string, error) {
	bot, _, err := a.routineBot(ctx, wf.OrgID, wf.BotID)
	if err != nil || bot == nil {
		return "", err
	}
	in := botPromptInput{Bot: *bot}
	if in.Person, in.Company, err = a.botPromptNames(ctx, wf.OrgID, userID); err != nil {
		return "", err
	}
	if in.Rules, err = a.botRules(ctx, bot.ID); err != nil {
		return "", err
	}
	if in.Notes, err = a.botPromptNotes(ctx, bot.ID, wf.Name+" "+wf.Goal+" "+wf.Description); err != nil {
		return "", err
	}
	return botHolder(in), nil
}
