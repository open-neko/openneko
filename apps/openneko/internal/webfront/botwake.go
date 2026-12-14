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

func botWakeMessage(event string) string {
	if event == "" {
		return ""
	}
	return "A workflow that you watch wrote a new output. Read it in <event>."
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

// BotWake is the bot_wake job: one turn of a bot that an observation
// started. The bot reads the event and writes to its chat. After the turn
// starts the job returns no error, so River never repeats a paid turn.
func (a *API) BotWake(ctx context.Context, job jobs.BotWakeArgs) error {
	var threadID *string
	var owner string
	err := a.DB.QueryRow(ctx, `select thread_id::text, owner_user_id from bot where org_id = $1 and id = $2::uuid`,
		job.OrgID, job.BotID).Scan(&threadID, &owner)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && threadID == nil) {
		log.Printf("[bot-wake] bot %s has no chat; skipping observation %s", job.BotID, job.ObservationID)
		return nil
	}
	if err != nil {
		return err
	}
	event, err := a.botEvent(ctx, job.OrgID, job.ObservationID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && event == "") {
		log.Printf("[bot-wake] observation %s has no content; skipping", job.ObservationID)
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
	request := "wake-" + job.ObservationID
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
		runID, _, err = insertWorkRun(ctx, tx, job.OrgID, *threadID, owner, role, "chat", "", request, "")
		return err
	})
	if errors.Is(err, jobs.ErrBotBusy) {
		return err
	}
	if runID, _, err = a.workRunCreated(ctx, job.OrgID, runID, existing, owner, role, err); err != nil {
		var over *spendExceeded
		if errors.As(err, &over) {
			log.Printf("[bot-wake] bot %s: the spend budget refused the wake for observation %s", job.BotID, job.ObservationID)
			return nil
		}
		return err
	}
	if existing && status != "queued" {
		return nil
	}
	o := chatTurnOptions{OrgID: job.OrgID, ThreadID: *threadID, RunID: runID, Event: event, Channel: "web",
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
