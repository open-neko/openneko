package webfront

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/open-neko/neko/apps/openneko/internal/jobs"
)

const botEventBodyChars = 4000

func botWakeMessage(event, routine, goal string, named bool) string {
	switch {
	case goal != "":
		return "It is time to check one of your goals. Read it in <goal>."
	case named:
		return "The latest message of this group chat names you. Answer it."
	case routine != "":
		return "It is time for one of your routines. Read it in <routine>."
	case event != "":
		return "A workflow that you watch has news. Read it in <event>."
	}
	return ""
}

// botEvent is the text of the output that an observation points at, as the
// bot reads it.
func (a *API) botEvent(ctx context.Context, orgID, observationID string) (string, error) {
	var workflow, kind, title, body, mood string
	var waiting int
	err := a.DB.QueryRow(ctx, `select coalesce(w.name, ''), coalesce(wo.kind, ''), coalesce(nullif(wo.title, ''), o.title, ''),
			coalesce(nullif(wo.body, ''), o.body, ''), coalesce(wo.mood, o.mood, ''),
			(select count(*) from action_request q where q.org_id = o.org_id and q.workflow_run_id = wo.workflow_run_id
				and q.status = 'pending_approval')
		from observation o
		left join workflow_output wo on wo.id = o.source_output_id
		left join workflow_run wr on wr.id = wo.workflow_run_id
		left join workflow_definition w on w.id = wr.workflow_id
		where o.org_id = $1 and o.id = $2::uuid`, orgID, observationID).Scan(&workflow, &kind, &title, &body, &mood, &waiting)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	line := func(label, value string) {
		if value = jsTrim(value); value != "" {
			fmt.Fprintf(&b, "%s: %s\n", label, value)
		}
	}
	line("Workflow", workflow)
	line("Output kind", kind)
	line("Mood", mood)
	line("Title", title)
	if waiting > 0 {
		fmt.Fprintf(&b, "Actions of this run that wait for approval: %d\n", waiting)
	}
	if body = jsTrim(body); body != "" {
		b.WriteString("\n" + truncateUTF16Units(body, botEventBodyChars) + "\n")
	}
	return jsTrim(b.String()), nil
}

// botRunEvent is the text of a workflow run that ended with no output, as
// the bot reads it.
func (a *API) botRunEvent(ctx context.Context, orgID, workflowRunID string) (string, error) {
	var workflow, status string
	var summary, runErr *string
	err := a.DB.QueryRow(ctx, `select d.name, r.status, r.summary, r.error from workflow_run r
		join workflow_definition d on d.id = r.workflow_id where r.org_id = $1 and r.id = $2::uuid`,
		orgID, workflowRunID).Scan(&workflow, &status, &summary, &runErr)
	if err != nil {
		return "", err
	}
	state := map[string]string{"completed": "finished", "failed": "failed", "cancelled": "stopped", "needs_input": "waits for input"}[status]
	var b strings.Builder
	fmt.Fprintf(&b, "Workflow: %s\nRun state: %s\n", workflow, orDefault(state, status))
	for _, text := range []string{deref(summary), deref(runErr)} {
		if text = jsTrim(text); text != "" {
			b.WriteString("\n" + truncateUTF16Units(text, botEventBodyChars) + "\n")
		}
	}
	return jsTrim(b.String()), nil
}

// BotWake is the bot_wake job: one turn of a bot that an observation, a
// routine or the end of a workflow run started. The bot writes to its chat.
// After the turn starts the job returns no error, so River never repeats a
// paid turn.
func (a *API) BotWake(ctx context.Context, job jobs.BotWakeArgs) error {
	var threadID *string
	var owner string
	err := a.DB.QueryRow(ctx, `select thread_id::text, owner_user_id from bot where org_id = $1 and id = $2::uuid`,
		job.OrgID, job.BotID).Scan(&threadID, &owner)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && threadID == nil && job.MessageID == "") {
		log.Printf("[bot-wake] bot %s has no chat; skipping the wake", job.BotID)
		return nil
	}
	if err != nil {
		return err
	}
	var event, routine, goal, request string
	named := false
	switch {
	case job.MessageID != "":
		request = "named-" + job.MessageID + "-" + job.BotID
		var member bool
		err = a.DB.QueryRow(ctx, `select exists (select 1 from chat_member m join work_thread t on t.id = m.thread_id
			join work_message w on w.thread_id = t.id and w.id::text = $3
			where m.thread_id::text = $1 and m.bot_id = $2::uuid and t.channel = 'group' and t.created_by_user_id = $4)`,
			job.GroupThreadID, job.BotID, job.MessageID, owner).Scan(&member)
		if err == nil && !member {
			log.Printf("[bot-wake] bot %s is no member of group chat %s; skipping", job.BotID, job.GroupThreadID)
			return nil
		}
		threadID, named = &job.GroupThreadID, true
	case job.RoutineID != "":
		request = "routine-" + job.RoutineID + "-" + job.FireAt
		err = a.DB.QueryRow(ctx, `select instruction from bot_routine where bot_id = $1::uuid and id = $2::uuid and enabled`,
			job.BotID, job.RoutineID).Scan(&routine)
	case job.GoalID != "":
		request = "goal-" + job.GoalID + "-" + job.FireAt
		var g *botGoal
		if g, err = a.botGoalForWake(ctx, job.BotID, job.GoalID); err == nil && g != nil {
			goal = g.ID
		}
	case job.WorkflowRunID != "":
		request = "run-" + job.WorkflowRunID
		event, err = a.botRunEvent(ctx, job.OrgID, job.WorkflowRunID)
	default:
		request = "wake-" + job.ObservationID
		event, err = a.botEvent(ctx, job.OrgID, job.ObservationID)
	}
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && event == "" && routine == "" && goal == "" && !named) {
		log.Printf("[bot-wake] the cause of %s has no content; skipping", request)
		return nil
	}
	if err != nil {
		return err
	}
	role, err := a.role(ctx, job.OrgID, owner)
	if err != nil {
		return err
	}
	if err := a.ensureHostConfigProvisioned(ctx, job.OrgID); err != nil {
		return err
	}
	packActions, err := a.packActionDescriptors(ctx, job.OrgID)
	if err != nil {
		return err
	}
	var runID, status string
	var existing bool
	err = pgx.BeginFunc(ctx, a.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `select 1 from work_thread where id = $1 for no key update`, *threadID); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `select id::text, status from work_run where thread_id = $1 and client_request_id = $2`,
			*threadID, request).Scan(&runID, &status)
		if err == nil {
			existing = true
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		var live bool
		if err := tx.QueryRow(ctx, `select exists (select 1 from work_run where thread_id = $1 and status in ('queued', 'running'))`,
			*threadID).Scan(&live); err != nil {
			return err
		}
		if live {
			return jobs.ErrBotBusy
		}
		if runID, _, err = insertWorkRun(ctx, tx, job.OrgID, *threadID, owner, role, "chat", "", request, ""); err != nil {
			return err
		}
		if job.RoutineID != "" {
			_, err = tx.Exec(ctx, `delete from bot_routine where id = $1::uuid and once`, job.RoutineID)
		}
		if err != nil || !named {
			return err
		}
		_, err = tx.Exec(ctx, `update work_run set bot_id = $2::uuid where id = $1::uuid`, runID, job.BotID)
		return err
	})
	if errors.Is(err, jobs.ErrBotBusy) {
		return err
	}
	if runID, _, err = a.workRunCreated(ctx, job.OrgID, runID, existing, owner, role, err); err != nil {
		var over *spendExceeded
		if errors.As(err, &over) {
			log.Printf("[bot-wake] bot %s: the spend budget refused %s", job.BotID, request)
			return nil
		}
		return err
	}
	if existing && status != "queued" {
		return nil
	}
	o := chatTurnOptions{OrgID: job.OrgID, ThreadID: *threadID, RunID: runID, Event: event, Routine: routine, Goal: goal, Named: named, Channel: "web",
		IncludeUxMetadata: true, PackActions: packActions, resolve: a.turnResolve, runCore: a.turnCore}
	done, err := a.startChatRun(ctx, o)
	if errors.Is(err, errRunStarted) {
		return nil
	}
	if err != nil {
		return err
	}
	select {
	case <-done:
	case <-ctx.Done():
		a.abortRun(runID)
		<-done
	}
	return nil
}
