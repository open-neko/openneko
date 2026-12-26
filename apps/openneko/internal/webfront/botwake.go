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

const (
	botEventBodyChars = 4000
	botEventOutputs   = 5
	// botInboxTurnItems is the most results that one turn of a bot takes.
	botInboxTurnItems = 10
)

func botWakeMessage(event, goal string, named bool) string {
	switch {
	case goal != "":
		return "It is time to check one of your goals. Read it in <goal>."
	case named:
		return "The latest message of this group chat names you. Answer it."
	case event != "":
		return "Your inbox has news. Read it in <inbox>."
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

// botRunEvent is the text of a workflow run that ended, as the bot reads it:
// its state, its outputs and its summary.
func (a *API) botRunEvent(ctx context.Context, orgID, workflowRunID string) (string, error) {
	var workflow, status string
	var summary, runErr *string
	var waiting int
	var asked bool
	err := a.DB.QueryRow(ctx, `select d.name, r.status, r.summary, r.error,
			(select count(*) from action_request q where q.org_id = r.org_id and q.workflow_run_id = r.id and q.status = 'pending_approval'),
			coalesce(r.trigger_payload->>'askedInChat', '') = 'true'
		from workflow_run r join workflow_definition d on d.id = r.workflow_id where r.org_id = $1 and r.id = $2::uuid`,
		orgID, workflowRunID).Scan(&workflow, &status, &summary, &runErr, &waiting, &asked)
	if err != nil {
		return "", err
	}
	state := map[string]string{"completed": "finished", "failed": "failed", "cancelled": "stopped", "needs_input": "waits for input"}[status]
	var b strings.Builder
	fmt.Fprintf(&b, "Workflow: %s\nRun state: %s\n", workflow, orDefault(state, status))
	if asked {
		b.WriteString("Your person asked for this run in the chat. Report its result, also when nothing needs attention.\n")
	}
	if waiting > 0 {
		fmt.Fprintf(&b, "Actions of this run that wait for approval: %d\n", waiting)
	}
	rows, err := a.DB.Query(ctx, `select kind, coalesce(mood, ''), title, body from workflow_output
		where org_id = $1 and workflow_run_id = $2::uuid order by created_at, id limit $3`, orgID, workflowRunID, botEventOutputs)
	if err != nil {
		return "", err
	}
	var kind, mood, title, body string
	if _, err := pgx.ForEachRow(rows, []any{&kind, &mood, &title, &body}, func() error {
		fmt.Fprintf(&b, "\nOutput (%s%s): %s\n", kind, pick(mood != "", ", mood "+mood, ""), jsTrim(title))
		if body = jsTrim(body); body != "" {
			b.WriteString(truncateUTF16Units(body, botEventBodyChars) + "\n")
		}
		return nil
	}); err != nil {
		return "", err
	}
	for _, text := range []string{deref(summary), deref(runErr)} {
		if text = jsTrim(text); text != "" {
			b.WriteString("\n" + truncateUTF16Units(text, botEventBodyChars) + "\n")
		}
	}
	return jsTrim(b.String()), nil
}

// inboxItem is one result that waits for a bot.
type inboxItem struct {
	ID, WorkflowRunID, ObservationID, Note, NoteFrom string
}

// putInbox adds a result to the inbox of the bot. It adds nothing unless
// the result belongs there: a run of a workflow that the bot holds or
// follows, with the owner of the bot as the owner of a held workflow, or an
// observation that a watch of the bot made. A result that is in the inbox
// stays there once.
func putInbox(ctx context.Context, db querier, orgID, botID, workflowRunID, observationID string) error {
	if workflowRunID != "" {
		_, err := db.Exec(ctx, `insert into bot_inbox (org_id, bot_id, workflow_run_id)
			select r.org_id, b.id, r.id from workflow_run r
			join workflow_definition d on d.id = r.workflow_id and d.org_id = r.org_id
			join bot b on b.org_id = r.org_id and b.id = $2::uuid
			where r.org_id = $1 and r.id = $3::uuid and (
				(d.bot_id = b.id and d.owner_user_id = b.owner_user_id)
				or exists (select 1 from subscription s where s.org_id = r.org_id and s.bot_id = b.id and s.enabled
					and s.filter->>'workflow_id' = d.id::text))
			on conflict do nothing`, orgID, botID, workflowRunID)
		return err
	}
	_, err := db.Exec(ctx, `insert into bot_inbox (org_id, bot_id, observation_id)
		select o.org_id, s.bot_id, o.id from observation o
		join subscription s on s.id = o.subscription_id and s.org_id = o.org_id and s.bot_id = $2::uuid
		where o.org_id = $1 and o.id = $3::uuid and o.consumer_kind = 'bot'
		on conflict do nothing`, orgID, botID, observationID)
	return err
}

const inboxItemColumns = `id::text, coalesce(workflow_run_id::text, ''), coalesce(observation_id::text, ''), coalesce(note, ''), coalesce(note_from, '')`

// waitingInbox gives the oldest items that no turn of the bot took.
func (a *API) waitingInbox(ctx context.Context, db querier, botID string) ([]inboxItem, error) {
	rows, err := db.Query(ctx, `select `+inboxItemColumns+` from bot_inbox where bot_id = $1::uuid and taken_at is null and message_id is null
		order by created_at, id limit $2`, botID, botInboxTurnItems)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[inboxItem])
}

// inboxText is the items as the bot reads them. Each item says where it
// comes from: a routine that the bot holds, a workflow that it follows, or
// a part of the app that left a note.
// An item whose run or output is gone has no text.
func (a *API) inboxText(ctx context.Context, orgID, botID string, items []inboxItem) (string, error) {
	var parts []string
	for _, it := range items {
		var text string
		var held bool
		var err error
		if it.Note != "" {
			parts = append(parts, "From: "+it.NoteFrom+"\n"+it.Note)
			continue
		}
		if it.WorkflowRunID != "" {
			err = a.DB.QueryRow(ctx, `select d.bot_id is not distinct from $2::uuid from workflow_run r
				join workflow_definition d on d.id = r.workflow_id where r.id = $1::uuid`, it.WorkflowRunID, botID).Scan(&held)
			if err == nil {
				text, err = a.botRunEvent(ctx, orgID, it.WorkflowRunID)
			}
		} else {
			text, err = a.botEvent(ctx, orgID, it.ObservationID)
		}
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return "", err
		}
		if text != "" {
			parts = append(parts, "From: "+pick(held, "a routine of yours", "a workflow that you follow")+"\n"+text)
		}
	}
	if len(parts) < 2 {
		return strings.Join(parts, ""), nil
	}
	for i := range parts {
		parts[i] = fmt.Sprintf("[%d of %d]\n%s", i+1, len(parts), parts[i])
	}
	return strings.Join(parts, "\n\n"), nil
}

// takeWaitingInbox gives a turn that a message of the person started the
// results that wait, as text, and marks them as taken by that turn.
func (a *API) takeWaitingInbox(ctx context.Context, orgID, botID, runID string) (string, error) {
	var text string
	err := pgx.BeginFunc(ctx, a.DB, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `select `+inboxItemColumns+` from bot_inbox where bot_id = $1::uuid and message_id is null
			and (taken_at is null or taken_run_id::text = $3) order by created_at, id limit $2 for update`, botID, botInboxTurnItems, runID)
		if err != nil {
			return err
		}
		items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[inboxItem])
		if err != nil || len(items) == 0 {
			return err
		}
		if text, err = a.inboxText(ctx, orgID, botID, items); err != nil {
			return err
		}
		return takeInbox(ctx, tx, items, runID)
	})
	return text, err
}

// inboxPersonMessage records the message of a person in the inbox of the
// bot that answers it: the bot of the chat, or the first bot that a group
// message names. The run of the message takes it at once.
func (a *API) inboxPersonMessage(ctx context.Context, orgID, threadID, runID string, named []chatBot) error {
	botID := ""
	if len(named) > 0 {
		botID = named[0].ID
	} else if bot, err := a.threadBotFor(ctx, orgID, threadID); err != nil || bot == nil {
		return err
	} else {
		botID = bot.ID
	}
	_, err := a.DB.Exec(ctx, `insert into bot_inbox (org_id, bot_id, message_id, taken_run_id, taken_at)
		select m.org_id, $2::uuid, m.id, m.run_id, now() from work_message m
		where m.org_id = $1 and m.run_id::text = $3 and m.role = 'user' on conflict do nothing`, orgID, botID, runID)
	return err
}

// heldMessage is a message of the person that waits for the bot.
type heldMessage struct {
	InboxID, MessageID, Content string
}

// holdPersonMessage stores a message that the person sent to a busy bot.
// The message shows in the chat on each device, and the bot takes it when
// its turn ends. A repeated request gives the first message and its run.
func (a *API) holdPersonMessage(ctx context.Context, orgID, threadID, botID, message, replyTo, clientRequestID string) (messageID, runID string, err error) {
	err = pgx.BeginFunc(ctx, a.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `select 1 from work_thread where id = $1 for no key update`, threadID); err != nil {
			return err
		}
		if messageID, runID, err = heldRequest(ctx, tx, botID, clientRequestID); err != nil || messageID != "" {
			return err
		}
		if err := tx.QueryRow(ctx, `insert into work_message (org_id, thread_id, role, content, reply_to_id)
			values ($1, $2, 'user', $3, nullif($4, '')::uuid) returning id::text`, orgID, threadID, message, replyTo).Scan(&messageID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `insert into bot_inbox (org_id, bot_id, message_id, client_request_id) values ($1, $2::uuid, $3::uuid, $4)`,
			orgID, botID, messageID, nullable(clientRequestID)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `update work_thread set updated_at = now(), last_message_at = now() where id = $1`, threadID); err != nil {
			return err
		}
		if a.Jobs == nil {
			return nil
		}
		return a.Jobs.BotWake(ctx, tx, jobs.BotWakeArgs{OrgID: orgID, BotID: botID, MessageID: messageID})
	})
	return messageID, runID, err
}

// heldRequest finds the message that an earlier request with the same id
// stored, and the run that took it.
func heldRequest(ctx context.Context, db querier, botID, clientRequestID string) (messageID, runID string, err error) {
	if clientRequestID == "" {
		return "", "", nil
	}
	err = noRows(db.QueryRow(ctx, `select message_id::text, coalesce(taken_run_id::text, '') from bot_inbox
		where bot_id = $1::uuid and client_request_id = $2`, botID, clientRequestID).Scan(&messageID, &runID))
	return messageID, runID, err
}

// heldMessages are the messages of the person that wait for the bot, first
// sent first.
func heldMessages(ctx context.Context, db querier, botID, threadID string) ([]heldMessage, error) {
	rows, err := db.Query(ctx, `select i.id::text, m.id::text, m.content from bot_inbox i
		join work_message m on m.id = i.message_id and m.role = 'user' and m.run_id is null
		where i.bot_id = $1::uuid and i.taken_at is null and m.thread_id = $2 order by m.created_at, m.id`, botID, threadID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[heldMessage])
}

// wakeForHeld starts the turn for the messages that wait in the chat of a
// bot. The turn that just ended calls it.
func (a *API) wakeForHeld(ctx context.Context, orgID, threadID string) {
	bot, err := a.threadBotFor(ctx, orgID, threadID)
	if err != nil || bot == nil {
		return
	}
	held, err := heldMessages(ctx, a.DB, bot.ID, threadID)
	if err != nil || len(held) == 0 {
		return
	}
	if err := a.BotWake(ctx, jobs.BotWakeArgs{OrgID: orgID, BotID: bot.ID, MessageID: held[0].MessageID}); err != nil && !errors.Is(err, jobs.ErrBotBusy) {
		log.Printf("[bot-inbox] the messages that wait for bot %s did not start: %v", bot.ID, err)
	}
}

func takeInbox(ctx context.Context, tx pgx.Tx, items []inboxItem, runID string) error {
	ids := make([]string, len(items))
	for i, it := range items {
		ids[i] = it.ID
	}
	_, err := tx.Exec(ctx, `update bot_inbox set taken_run_id = $2::uuid, taken_at = now() where id::text = any($1) and taken_at is null`, ids, runID)
	return err
}

// BotWake is the bot_wake job: one turn of a bot that a goal, a group
// message or its inbox started. An observation or the end of a workflow run
// goes to the inbox first, and the turn takes all that waits there. The bot
// writes to its chat.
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
	var event, goal, request string
	var items []inboxItem
	var held []heldMessage
	named := false
	switch {
	case job.Setup:
		if threadID == nil {
			return nil
		}
		request = "setup-" + job.BotID
	case job.MessageID != "" && job.GroupThreadID == "":
		if threadID == nil {
			return nil
		}
		if held, err = heldMessages(ctx, a.DB, job.BotID, *threadID); err != nil {
			return err
		}
		if len(held) > 0 {
			request = "held-" + held[0].InboxID
		} else if err = noRows(a.DB.QueryRow(ctx, `select client_request_id from work_run where thread_id = $1 and status = 'queued'
			and client_request_id like 'held-%' order by created_at limit 1`, *threadID).Scan(&request)); err != nil || request == "" {
			return err
		}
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
		log.Printf("[bot-wake] routine %s now runs as a workflow of the bot; skipping the old wake", job.RoutineID)
		return nil
	case job.GoalID != "":
		request = "goal-" + job.GoalID + "-" + job.FireAt
		var g *botGoal
		if g, err = a.botGoalForWake(ctx, job.BotID, job.GoalID); err == nil && g != nil {
			goal = g.ID
		}
	default:
		if job.InboxID == "" {
			if err = putInbox(ctx, a.DB, job.OrgID, job.BotID, job.WorkflowRunID, job.ObservationID); err != nil {
				return err
			}
		}
		if items, err = a.waitingInbox(ctx, a.DB, job.BotID); err != nil {
			return err
		}
		if len(items) == 0 {
			// An earlier attempt of this job, or the turn of another job, took the item.
			rows, qerr := a.DB.Query(ctx, `select `+inboxItemColumns+` from bot_inbox where taken_run_id = (select i.taken_run_id from bot_inbox i
				join work_run r on r.id = i.taken_run_id and r.status = 'queued'
				where i.bot_id = $1::uuid and (i.workflow_run_id::text = $2 or i.observation_id::text = $3 or i.id::text = $4) limit 1) order by created_at, id`,
				job.BotID, job.WorkflowRunID, job.ObservationID, job.InboxID)
			if qerr != nil {
				return qerr
			}
			if items, err = pgx.CollectRows(rows, pgx.RowToStructByPos[inboxItem]); err != nil {
				return err
			}
			if len(items) == 0 {
				return nil
			}
		}
		request = "inbox-" + items[0].ID
		event, err = a.inboxText(ctx, job.OrgID, job.BotID, items)
	}
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && event == "" && goal == "" && !named && !job.Setup && !strings.HasPrefix(request, "held-")) {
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
		if err := takeInbox(ctx, tx, items, runID); err != nil {
			return err
		}
		// The messages move below the answer that they waited for, in the order sent.
		for _, h := range held {
			if _, err := tx.Exec(ctx, `update work_message set run_id = $2::uuid, created_at = clock_timestamp() where id = $1::uuid`,
				h.MessageID, runID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `update bot_inbox set taken_run_id = $2::uuid, taken_at = now() where id = $1::uuid`,
				h.InboxID, runID); err != nil {
				return err
			}
		}
		if named {
			if _, err := tx.Exec(ctx, `update bot_inbox set taken_run_id = $3::uuid, taken_at = now()
				where bot_id = $1::uuid and message_id::text = $2 and taken_at is null`, job.BotID, job.MessageID, runID); err != nil {
				return err
			}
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
	var message string
	if strings.HasPrefix(request, "held-") {
		if err := a.DB.QueryRow(ctx, `select coalesce(string_agg(content, E'\n\n' order by created_at, id), '') from work_message
			where run_id = $1::uuid and role = 'user'`, runID).Scan(&message); err != nil {
			return err
		}
	}
	o := chatTurnOptions{OrgID: job.OrgID, ThreadID: *threadID, RunID: runID, Message: message, Event: event, Setup: job.Setup, Goal: goal, Named: named, Channel: "web",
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
