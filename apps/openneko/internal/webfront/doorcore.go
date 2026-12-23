package webfront

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// doorChannel marks a server thread that a door caller started.
const doorChannel = "door"

// doorRun is the state of one server agent run, as a door caller sees it.
type doorRun struct {
	ThreadID         string `json:"threadId"`
	RunID            string `json:"runId"`
	Status           string `json:"status"`
	Answer           string `json:"answer,omitempty"`
	Error            string `json:"error,omitempty"`
	WaitingApprovals int    `json:"waitingApprovals"`
	// Actions are the actions that the runs of the thread proposed, oldest
	// first, each with its state under the company's rules.
	Actions []doorAction `json:"actions,omitempty"`
	// Cards are the cards of the run's answer as the agent wrote them.
	// Surfaces are the same cards as the chat draws them.
	Cards    []string `json:"-"`
	Surfaces []*jsObj `json:"-"`
	// Files are the files that the run made, as the chat serves them.
	Files []doorFile `json:"files,omitempty"`
}

type doorFile struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

// doorAction is one action request as its requester sees it: what the
// action is, the facts an approver reads, and its state.
type doorAction struct {
	ID      string   `json:"action_id"`
	Request string   `json:"request"`
	Summary string   `json:"summary,omitempty"`
	Details []string `json:"details,omitempty"`
	Flags   []string `json:"flags,omitempty"`
	Status  string   `json:"status"`
	Reason  string   `json:"reason,omitempty"`
}

type doorWorkflow struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Enabled     bool   `json:"enabled"`
}

// doorProgress receives each step line ("status"), each part of the answer
// ("answer") and a restart of the answer ("answer_reset") while a run works.
type doorProgress func(kind, text string)

// doorRefusal is a failure that the caller can read and act on.
type doorRefusal string

func (e doorRefusal) Error() string { return string(e) }

// doorOrigin names the bot and the bot turn that start a server thread, or
// the access key of the pack service that starts it. It is empty for an
// outside client.
type doorOrigin struct{ BotID, RunID, ServiceKeyID string }

// doorAsk gives one message to the server agent as act and returns when the
// run ends. An empty threadID starts a new server thread.
func (a *API) doorAsk(ctx context.Context, act actor, threadID, message string, origin doorOrigin, progress doorProgress) (doorRun, error) {
	message = jsTrim(message)
	if message == "" {
		return doorRun{}, doorRefusal("the task text is required")
	}
	if act.UserID == "" {
		return doorRun{}, doorRefusal("sign in first")
	}
	if threadID == "" {
		if err := a.DB.QueryRow(ctx, `insert into work_thread (org_id, title, channel, created_by_user_id, backend_state, origin_bot_id, origin_run_id, pack_service_key_id)
			values ($1, $2, $3, $4, '{}', nullif($5, '')::uuid, nullif($6, '')::uuid, nullif($7, '')::uuid) returning id::text`,
			act.OrgID, suggestThreadTitle(message), doorChannel, act.UserID, origin.BotID, origin.RunID, origin.ServiceKeyID).Scan(&threadID); err != nil {
			return doorRun{}, err
		}
	} else if ok, err := a.doorThreadOwned(ctx, act, threadID, origin.ServiceKeyID); err != nil {
		return doorRun{}, err
	} else if !ok {
		return doorRun{}, doorRefusal("task not found")
	}
	if err := a.ensureHostConfigProvisioned(ctx, act.OrgID); err != nil {
		return doorRun{}, err
	}
	if origin.RunID != "" {
		shared, err := a.shareOriginUploads(ctx, act.OrgID, origin.RunID, threadID, message)
		if err != nil {
			return doorRun{}, err
		}
		message = shared
	}
	packActions, err := a.packActionDescriptors(ctx, act.OrgID)
	if err != nil {
		return doorRun{}, err
	}
	role := "member"
	if act.Admin {
		role = "admin"
	}
	runID, _, err := a.createChatRunOnce(ctx, act.OrgID, threadID, act.UserID, role, "", message, "")
	if err != nil {
		var live *runInFlight
		if errors.As(err, &live) {
			return doorRun{}, doorRefusal("this task is still running; wait for its answer")
		}
		var over *spendExceeded
		if errors.As(err, &over) {
			return doorRun{}, doorRefusal(over.message())
		}
		return doorRun{}, err
	}
	o := chatTurnOptions{OrgID: act.OrgID, ThreadID: threadID, RunID: runID, Message: message, Channel: doorChannel,
		PackActions: packActions, resolve: a.turnResolve, runCore: a.turnCore}
	done, err := a.startChatRun(ctx, o)
	if err != nil {
		return doorRun{}, err
	}
	a.followRun(ctx, runID, done, progress)
	return a.doorRunState(ctx, act, runID)
}

// followRun passes the live events of a run to progress until the run ends.
// When ctx ends first, it stops the run and waits for it.
func (a *API) followRun(ctx context.Context, runID string, done <-chan struct{}, progress doorProgress) {
	live := &liveQueue{signal: make(chan struct{}, 1)}
	if unsubscribe, ok := a.subscribeRun(runID, live.push); ok {
		defer unsubscribe()
	}
	drain := func() {
		if progress == nil {
			return
		}
		for _, e := range live.take() {
			o, ok := e.event.(*jsObj)
			if !ok {
				continue
			}
			kind, _ := o.get("type").(string)
			switch kind {
			case "status":
				if text, _ := o.get("message").(string); text != "" {
					progress("status", text)
				}
			case "message":
				if text, _ := o.get("content").(string); text != "" && o.get("role") == "assistant" {
					progress("answer", text)
				}
			case "answer_reset":
				progress("answer_reset", "")
			}
		}
	}
	for {
		select {
		case <-live.signal:
			drain()
		case <-done:
			drain()
			return
		case <-ctx.Done():
			a.abortRun(runID)
			<-done
			return
		}
	}
}

// doorThreadOwned reports whether a door thread belongs to act and was
// started by the same pack access key, or by no key when serviceKeyID is "".
func (a *API) doorThreadOwned(ctx context.Context, act actor, threadID, serviceKeyID string) (bool, error) {
	if act.UserID == "" || !isUUID(threadID) {
		return false, nil
	}
	var owned bool
	err := a.DB.QueryRow(ctx, `select coalesce(created_by_user_id = $3, false) and pack_service_key_id is not distinct from nullif($5, '')::uuid
		from work_thread where org_id = $1 and id = $2 and channel = $4`, act.OrgID, threadID, act.UserID, doorChannel, serviceKeyID).Scan(&owned)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return owned, err
}

// doorRunState reads a run that act owns: its state, its answer and the
// number of approvals that wait.
func (a *API) doorRunState(ctx context.Context, act actor, runID string) (doorRun, error) {
	if ok, err := a.workRunOwned(ctx, act, runID); err != nil {
		return doorRun{}, err
	} else if !ok {
		return doorRun{}, doorRefusal("run not found")
	}
	return a.doorRunRow(ctx, act.OrgID, runID)
}

// doorTaskState reads the latest run of a door thread that act owns.
func (a *API) doorTaskState(ctx context.Context, act actor, threadID, serviceKeyID string) (doorRun, error) {
	if ok, err := a.doorThreadOwned(ctx, act, threadID, serviceKeyID); err != nil {
		return doorRun{}, err
	} else if !ok {
		return doorRun{}, doorRefusal("task not found")
	}
	var runID string
	err := a.DB.QueryRow(ctx, `select id::text from work_run where org_id = $1 and thread_id = $2
		order by created_at desc, id desc limit 1`, act.OrgID, threadID).Scan(&runID)
	if errors.Is(err, pgx.ErrNoRows) {
		return doorRun{}, doorRefusal("task not found")
	}
	if err != nil {
		return doorRun{}, err
	}
	return a.doorRunRow(ctx, act.OrgID, runID)
}

func (a *API) doorRunRow(ctx context.Context, orgID, runID string) (doorRun, error) {
	out := doorRun{RunID: runID}
	if err := a.DB.QueryRow(ctx, `select r.thread_id::text, r.status, coalesce(r.error, ''),
		coalesce((select string_agg(m.content, E'\n\n' order by m.created_at, m.id) from work_message m
			where m.run_id = r.id and m.role = 'assistant'), '')
		from work_run r where r.org_id = $1 and r.id = $2`, orgID, runID).
		Scan(&out.ThreadID, &out.Status, &out.Error, &out.Answer); err != nil {
		return out, err
	}
	rows, err := a.DB.Query(ctx, `select q.id::text, q.kind, coalesce(q.payload, '{}'::jsonb), coalesce(q.summary, ''), q.status,
		coalesce(nullif(q.rejection_reason, ''), q.failure_reason, '')
		from action_request q join work_run r on r.id = q.work_run_id
		where q.org_id = $1 and r.thread_id = $2 order by q.created_at, q.id`, orgID, out.ThreadID)
	if err != nil {
		return out, err
	}
	type actionRow struct {
		doorAction
		kind    string
		payload []byte
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (actionRow, error) {
		var r actionRow
		err := row.Scan(&r.ID, &r.kind, &r.payload, &r.Summary, &r.Status, &r.Reason)
		return r, err
	})
	if err != nil {
		return out, err
	}
	if len(list) > 0 {
		env := a.approvalEnv(ctx, orgID)
		for _, r := range list {
			payload, _ := jsParse(r.payload)
			facts := buildApprovalFacts(r.kind, payload, env)
			r.Request, r.Details, r.Flags = facts.Headline, facts.Lines, facts.Flags
			out.Actions = append(out.Actions, r.doorAction)
		}
	}
	for _, act := range out.Actions {
		if act.Status == "pending_approval" {
			out.WaitingApprovals++
		}
	}
	made, err := a.DB.Query(ctx, `select coalesce(payload->'artifact'->>'path', ''), coalesce(payload->'artifact'->>'label', '')
		from work_run_event where org_id = $1 and run_id = $2 and kind = 'artifact' order by id`, orgID, runID)
	if err != nil {
		return out, err
	}
	files, err := pgx.CollectRows(made, func(row pgx.CollectableRow) (doorFile, error) {
		var f doorFile
		err := row.Scan(&f.Path, &f.Name)
		return f, err
	})
	if err != nil {
		return out, err
	}
	for _, f := range files {
		path, ok := canonicalRunArtifactPath(f.Path, runID)
		if !ok {
			continue
		}
		out.Files = append(out.Files, doorFile{Path: path, Name: orDefault(f.Name, filepath.Base(path))})
	}
	events, err := a.DB.Query(ctx, `select payload from work_run_event where org_id = $1 and run_id = $2 and kind = 'surface' order by id`, orgID, runID)
	if err != nil {
		return out, err
	}
	payloads, err := pgx.CollectRows(events, pgx.RowTo[[]byte])
	if err != nil {
		return out, err
	}
	for _, raw := range payloads {
		parsed, err := jsParse(raw)
		surface, ok := parsed.(*jsObj)
		if err != nil || !ok {
			continue
		}
		for _, body := range jsArray(surface.get("source")) {
			if text, ok := body.(string); ok {
				out.Cards = append(out.Cards, text)
			}
		}
		out.Surfaces = append(out.Surfaces, surface)
	}
	return out, nil
}

// doorWorkflows lists the workflows that act can see.
func (a *API) doorWorkflows(ctx context.Context, act actor) ([]doorWorkflow, error) {
	visible, err := a.workflowVisibility(ctx, act)
	if err != nil {
		return nil, err
	}
	rows, err := a.DB.Query(ctx, `select id::text, name, coalesce(description, ''), enabled, coalesce(owner_user_id, '')
		from workflow_definition where org_id = $1 order by name`, act.OrgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []doorWorkflow{}
	for rows.Next() {
		var w doorWorkflow
		var owner string
		if err := rows.Scan(&w.ID, &w.Name, &w.Description, &w.Enabled, &owner); err != nil {
			return nil, err
		}
		if visible(w.ID, owner) {
			out = append(out, w)
		}
	}
	return out, rows.Err()
}

// doorRunWorkflow starts a workflow that act can see and returns when the
// run ends.
func (a *API) doorRunWorkflow(ctx context.Context, act actor, workflowID, message string, progress doorProgress) (doorRun, error) {
	if !isUUID(workflowID) {
		return doorRun{}, doorRefusal("workflow not found")
	}
	hidden, err := a.workflowHidden(ctx, act, workflowID)
	if err != nil {
		return doorRun{}, err
	}
	if hidden {
		return doorRun{}, doorRefusal("workflow not found")
	}
	if err := a.ensureHostConfigProvisioned(ctx, act.OrgID); err != nil {
		return doorRun{}, err
	}
	message = jsTrim(message)
	var userMessage any
	if message != "" {
		userMessage = message
	}
	payload := jsObjOf("userMessage", userMessage)
	p, err := a.prepareWorkflowRun(ctx, act.OrgID, workflowID, "manual", payload, workflowRunOrigin{})
	if err != nil {
		return doorRun{}, doorRefusal(err.Error())
	}
	o := workflowTurnOptions{Workflow: p.workflow, WorkflowRunID: p.workflowRunID, TriggerKind: "manual", ThreadID: p.threadID,
		RunID: p.runID, TriggerPayload: payload, UserMessage: message, Mode: "live",
		resolve: a.turnResolve, runCore: a.turnCore}
	done, err := a.startWorkflowRun(ctx, act.OrgID, o)
	if err != nil {
		return doorRun{}, err
	}
	a.followRun(ctx, p.runID, done, progress)
	// A workflow thread has no owner. The caller's right is the workflow
	// visibility check above.
	return a.doorRunRow(ctx, act.OrgID, p.runID)
}

// doorLines cuts streamed answer text into whole lines for a progress
// message. add returns the lines that are complete; rest returns the tail.
type doorLines struct{ pending strings.Builder }

func (l *doorLines) add(text string) string {
	l.pending.WriteString(text)
	all := l.pending.String()
	cut := strings.LastIndexByte(all, '\n')
	if cut < 0 {
		return ""
	}
	l.pending.Reset()
	l.pending.WriteString(all[cut+1:])
	return strings.TrimRight(all[:cut], "\n")
}

func (l *doorLines) rest() string {
	out := l.pending.String()
	l.pending.Reset()
	return out
}

// shareOriginUploads gives a task the files that the person attached in the
// chat of the run that started it, and points the message at the task's copy.
func (a *API) shareOriginUploads(ctx context.Context, orgID, originRunID, taskThreadID, message string) (string, error) {
	var from string
	err := a.DB.QueryRow(ctx, `select thread_id::text from work_run where org_id = $1 and id = $2::uuid`, orgID, originRunID).Scan(&from)
	if errors.Is(err, pgx.ErrNoRows) || from == taskThreadID {
		return message, nil
	}
	if err != nil {
		return "", err
	}
	roots, err := orgWorkspace(orgID)
	if err != nil {
		return "", err
	}
	fromSeg := unsafeSegmentPattern.ReplaceAllString(from, "_")
	toSeg := unsafeSegmentPattern.ReplaceAllString(taskThreadID, "_")
	if err := linkUploads(filepath.Join(roots.Uploads, fromSeg), filepath.Join(roots.Uploads, toSeg)); err != nil {
		return "", err
	}
	message = strings.ReplaceAll(message, "uploads/"+fromSeg+"/", "uploads/"+toSeg+"/")
	var asked string
	if err := noRows(a.DB.QueryRow(ctx, `select content from work_message where org_id = $1 and run_id = $2::uuid and role = 'user'
		order by created_at limit 1`, orgID, originRunID).Scan(&asked)); err != nil {
		return "", err
	}
	var unnamed []string
	for _, m := range regexp.MustCompile(regexp.QuoteMeta("uploads/"+fromSeg+"/")+`[^\s()]+`).FindAllString(asked, -1) {
		path := "uploads/" + toSeg + "/" + filepath.Base(m)
		if !strings.Contains(message, path) && !slices.Contains(unnamed, "- "+path) {
			unnamed = append(unnamed, "- "+path)
		}
	}
	if len(unnamed) > 0 {
		message += "\n\nThe person attached:\n" + strings.Join(unnamed, "\n")
	}
	return message, nil
}

// linkUploads puts each regular file of src in dst. It links the file and
// copies it when a link is not possible. A file that dst holds stays.
func linkUploads(src, dst string) error {
	entries, err := os.ReadDir(src)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return err
		}
		target := filepath.Join(dst, e.Name())
		if _, err := os.Lstat(target); err == nil {
			continue
		}
		source := filepath.Join(src, e.Name())
		if os.Link(source, target) == nil {
			continue
		}
		data, err := os.ReadFile(source)
		if err != nil {
			return err
		}
		if err := os.WriteFile(target, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}
