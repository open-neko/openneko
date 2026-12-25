package webfront

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
)

// A bot turn is one answer of a bot in its own chat. The bot has one tool
// server, the door, which gives company work to the server agent as the
// bot's person. The turn takes no agent slot: the server run that it starts
// takes one.

const (
	botMaxModelCalls = 40
	botTurnMarginMs  = 120_000
)

type botCoreInput struct {
	BotID string
	Actor runActorRow
	// Wake marks a turn that an event started, with no message of the person.
	Wake bool
	// AskFirst marks the check of a goal at level 2: the bot approves no
	// action in it.
	AskFirst bool
	// browsed is set when the turn used the browser of the computer.
	browsed atomic.Bool
	// reacted is set when the bot reacted to the message of its person.
	reacted atomic.Bool
}

func (tc *turnContext) botCore() *botCoreInput {
	if !tc.BotTurn || tc.Bot == nil {
		return nil
	}
	return &botCoreInput{BotID: tc.Bot.ID, Actor: tc.Actor, Wake: tc.BotWake, AskFirst: tc.GoalCheck != nil && tc.GoalCheck.Level < 3}
}

type botPromptInput struct {
	Bot                              threadBot
	Person, Company                  string
	Messages                         []promptMessage
	CurrentUserMessage, PriorSummary string
	// Event is the output that woke the bot. It is data, with no message.
	Event string
	// Routine is the instruction of the routine that woke the bot.
	Routine  string
	Rules    []botRule
	Watches  []botWatched
	Notes    []botNote
	Routines []botTimed
	Goals    []botGoal
	// Tasks are the latest tasks that the bot gave the company agent.
	Tasks []botTask
	// Checked is the goal whose check woke the bot.
	Checked  *botGoal
	JobTitle string
	Now      string
	// Group holds the bots of the group chat. Named marks a turn that a
	// message started by @name with no message to this bot alone.
	Group []chatBot
	Named bool
	// Computer is true when the bot has a computer.
	Computer bool
	// Reply is the message that the person's message replies to.
	Reply     *botReply
	Reactions []botReaction
	Ontology  string
}

func buildBotPrompt(in botPromptInput) string {
	job := ""
	if instructions := jsTrim(in.Bot.Instructions); instructions != "" {
		job = section("bot_job", "instructions", instructions)
	}
	summary := ""
	if in.PriorSummary != "" {
		summary = "[Earlier conversation summary]\n" + in.PriorSummary + "\n\n"
	}
	person := orDefault(in.Person, "the operator")
	if len(in.Rules) > 0 {
		lines := make([]string, len(in.Rules))
		for i, r := range in.Rules {
			lines[i] = "- [" + r.Kind + "] " + r.Text + " (rule_id " + r.ID + ")"
		}
		job += "\n\n" + section("bot_rules", "person", person, "lines", strings.Join(lines, "\n"))
	}
	if len(in.Watches) > 0 {
		lines := make([]string, len(in.Watches))
		for i, w := range in.Watches {
			lines[i] = "- " + w.Workflow + " (workflow id " + w.WorkflowID + ")"
		}
		job += "\n\n" + section("bot_watches", "lines", strings.Join(lines, "\n"))
	}
	if len(in.Routines) > 0 {
		job += "\n\n" + section("bot_routines", "lines", botTimedLines(in.Routines))
	}
	if len(in.Goals) > 0 {
		job += "\n\n" + section("bot_goals", "lines", botGoalLines(in.Goals))
	}
	if len(in.Tasks) > 0 {
		job += "\n\n" + section("bot_tasks", "lines", botTaskLines(in.Tasks))
	}
	if len(in.Notes) > 0 {
		job += "\n\n" + section("bot_memory", "person", person, "lines", botNoteLines(in.Notes))
	}
	if in.Ontology != "" {
		job += "\n\n" + section("bot_ontology", "person", person, "overview", in.Ontology)
	}
	if in.Computer {
		job += "\n\n" + section("bot_computer", "person", person)
	}
	if len(in.Group) > 0 {
		names := make([]string, len(in.Group))
		for i, m := range in.Group {
			names[i] = "@" + m.Name
		}
		job = section("bot_group", "person", person, "name", in.Bot.Name, "members", strings.Join(names, ", ")) + "\n\n" + job
	}
	if title := jsTrim(in.JobTitle); title != "" {
		job = section("bot_person", "person", person, "title", title) + "\n\n" + job
	}
	head := section("bot_turn", "name", in.Bot.Name, "person", person,
		"company", orDefault(in.Company, "the company"), "job", jsTrim(job), "now", in.Now)
	head = strings.ReplaceAll(head, "\n\n\n\n", "\n\n") + "\n\n"
	var body string
	switch {
	case in.Named:
		body = section("bot_named", "summaryBlock", summary, "transcript_lines", formatTranscript(in.Messages), "person", person)
	case in.Checked != nil:
		body = section("bot_goal_wake", "summaryBlock", summary, "transcript_lines", formatTranscript(in.Messages),
			"goal", botGoalWakeText(*in.Checked, person), "person", person)
	case in.Routine != "":
		body = section("bot_routine_wake", "summaryBlock", summary, "transcript_lines", formatTranscript(in.Messages),
			"routine", in.Routine, "person", person)
	case in.Event != "":
		body = section("bot_wake", "summaryBlock", summary, "transcript_lines", formatTranscript(in.Messages),
			"event", in.Event, "person", person)
	default:
		body = section("transcript", "summaryBlock", summary,
			"transcript_lines", formatTranscript(in.Messages), "currentUserMessage", botMessageWithSelection(in.CurrentUserMessage))
	}
	return head + body + botFeedbackSections(in)
}

func (a *API) botPromptNames(ctx context.Context, orgID, userID string) (person, company string, err error) {
	err = noRows(a.DB.QueryRow(ctx, `select coalesce(nullif(u.name, ''), u.email, ''), o.name
		from organization o left join app_user u on u.org_id = o.id and u.id = $2 where o.id = $1`, orgID, userID).Scan(&person, &company))
	return person, company, err
}

// runBotCore runs the model loop of a bot turn with the door as its only
// tool server.
func (a *API) runBotCore(ctx context.Context, in agentCoreInput) (axRunResult, error) {
	var ontology []toolDef
	if in.Ontology {
		ontology = a.ontologyTools("neko_bot", in.OrgID, false)
	}
	tools := newToolServer(toolGroup{static: slices.Concat(a.botDoorTools(in), a.botOwnTools(in), a.botReactTools(in), a.botMemoryTools(in), a.botRoutineTools(in), a.botGoalTools(in), a.botComputerTools(in), ontology)})
	if in.afterTools != nil {
		in.afterTools(tools)
	}
	o := axTurnOptions{
		Prompt: in.Prompt, UserMessage: botMessageWithSelection(in.UserMessage), OrgID: in.OrgID, ThreadID: in.ThreadID, Tag: "bot " + in.RunID,
		RunID: in.RunID, RunKind: "work", BackendState: in.BackendState,
		Servers: []string{"neko_door", "neko_bot"}, Tools: tools, NativeDelegationOff: true, NoFileTools: true,
		TimeoutMs: agentLimitsFor("chat").TimeoutMs + botTurnMarginMs, MaxModelCalls: botMaxModelCalls,
		Keys: in.Keys, Socket: in.Socket, Emit: in.Emit,
	}
	var err error
	if o.Door, err = a.keyDoor(in.Socket); err != nil {
		return axRunResult{}, err
	}
	started := time.Now()
	res, err := runAx(ctx, in.Backend, o)
	if in.Bot != nil && in.Bot.browsed.Load() {
		a.recordBotDownloads(context.WithoutCancel(ctx), in.OrgID, in.Bot, started)
	}
	return res, err
}

// botDoorTools are the task tools of the door for a bot turn. Each call acts
// as the bot's person, and the step lines of the server agent go into the
// bot chat while the bot waits.
func (a *API) botDoorTools(in agentCoreInput) []toolDef {
	origin := doorOrigin{BotID: in.Bot.BotID, RunID: in.RunID}
	person := func(ctx context.Context) (actor, error) {
		act, err := a.runEntitlement(ctx, in.OrgID, in.Bot.Actor, "")
		if err == nil && act.UserID == "" {
			err = doorRefusal("this bot has no person")
		}
		return act, err
	}
	steps := func(ctx context.Context) doorProgress {
		return func(kind, text string) {
			if kind != "status" || in.Emit == nil {
				return
			}
			if err := in.Emit(ctx, statusEvent(text)); err != nil {
				log.Printf("[bot] step line for %s not stored: %v", in.RunID, err)
			}
		}
	}
	var showMu sync.Mutex
	shown := map[string]bool{}
	tasks := map[string]string{}
	ask := func(ctx context.Context, taskID, message string) (doorRun, error) {
		act, err := person(ctx)
		if err != nil {
			return doorRun{}, err
		}
		if in.Emit != nil {
			if err := in.Emit(ctx, statusEvent("Asked the company agent…")); err != nil {
				return doorRun{}, err
			}
		}
		_, selection := splitWorkMentions(in.UserMessage)
		run, err := a.doorAsk(ctx, act, taskID, message+selection, origin, steps(ctx))
		if err == nil && in.Emit != nil {
			if err := showTaskFiles(ctx, in.Emit, run.Files); err != nil {
				log.Printf("[bot] files of task run %s not shown: %v", run.RunID, err)
			}
		}
		if err == nil {
			for _, action := range run.Actions {
				showMu.Lock()
				skip := action.Status != "pending_approval" || shown[action.ID]
				shown[action.ID] = true
				showMu.Unlock()
				if skip {
					continue
				}
				if err := a.showApproval(ctx, in.Emit, act, action.ID); err != nil {
					log.Printf("[bot] approval card for %s not shown: %v", action.ID, err)
				}
			}
		}
		return run, err
	}
	return []toolDef{
		{server: "neko_door", name: "delegate_task",
			description: "Start a new task for the OpenNeko agent of this company and get its answer. A task can take several minutes. The result's content[0] is JSON text with task_id, status, answer and actions; read it with JSON.parse.",
			props:       []toolProp{strProp("task", 1, 8000, true)},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				task := jsTrim(stringArg(args, "task"))
				showMu.Lock()
				taskID := tasks[task]
				showMu.Unlock()
				if taskID != "" {
					act, err := person(ctx)
					if err != nil {
						return botDoorResult(doorRun{}, err)
					}
					return botDoorResult(a.doorTaskState(ctx, act, taskID, ""))
				}
				run, err := ask(ctx, "", stringArg(args, "task"))
				if err == nil && run.ThreadID != "" {
					showMu.Lock()
					tasks[task] = run.ThreadID
					showMu.Unlock()
				}
				return botDoorResult(run, err)
			}},
		{server: "neko_door", name: "continue_task",
			description: "Send the next message of a task: an answer to the agent's question, a correction, or a follow-up. The agent keeps the earlier messages of the task. The result has the same form as that of delegate_task.",
			props:       []toolProp{strProp("task_id", 1, 64, true), strProp("message", 1, 8000, true)},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				taskID := jsTrim(stringArg(args, "task_id"))
				if taskID == "" {
					return botDoorResult(doorRun{}, doorRefusal("task_id is required; start new work with delegate_task"))
				}
				return botDoorResult(ask(ctx, taskID, stringArg(args, "message")))
			}},
		{server: "neko_door", name: "show_task_cards",
			description: "Show the cards of a task in this chat: its tables, charts, maps and diagrams.",
			props:       []toolProp{strProp("task_id", 1, 64, true)},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				act, err := person(ctx)
				if err != nil {
					return botDoorResult(doorRun{}, err)
				}
				run, err := a.doorTaskState(ctx, act, jsTrim(stringArg(args, "task_id")), "")
				if err != nil {
					return botDoorResult(doorRun{}, err)
				}
				showMu.Lock()
				again := shown["cards "+run.RunID]
				shown["cards "+run.RunID] = true
				showMu.Unlock()
				if len(run.Surfaces) == 0 || in.Emit == nil {
					return toolResult{text: "this task has no cards", isError: true}, nil
				}
				if !again {
					// keep marks a card set that stands beside those of other tasks.
					for _, surface := range run.Surfaces {
						if err := in.Emit(ctx, jsObjOf("type", "surface", "messages", surface.get("messages"), "keep", true)); err != nil {
							return toolResult{}, err
						}
					}
				}
				return toolResult{text: `{"shown":true}`}, nil
			}},
		{server: "neko_door", name: "get_task_result",
			description: "Read the state, the latest answer and the state of each action of a task by its task_id. The result has the same form as that of delegate_task.",
			props:       []toolProp{strProp("task_id", 1, 64, true)},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				act, err := person(ctx)
				if err != nil {
					return botDoorResult(doorRun{}, err)
				}
				return botDoorResult(a.doorTaskState(ctx, act, jsTrim(stringArg(args, "task_id")), ""))
			}},
	}
}

func botDoorResult(run doorRun, err error) (toolResult, error) {
	var refusal doorRefusal
	if errors.As(err, &refusal) {
		return toolResult{text: string(refusal), isError: true}, nil
	}
	if err != nil {
		return toolResult{}, err
	}
	task := doorTask{TaskID: run.ThreadID, Status: run.Status, Answer: run.Answer, Error: run.Error,
		WaitingApprovals: run.WaitingApprovals, Actions: run.Actions, Files: run.Files}
	for _, card := range run.Cards {
		var parsed any
		if json.Unmarshal([]byte(card), &parsed) == nil {
			task.Cards = append(task.Cards, parsed)
		}
	}
	text, err := json.Marshal(task)
	return toolResult{text: string(text)}, err
}

const workMentionSentinel = "\n\n::neko-work-mentions::"

// splitWorkMentions gives a message without its selection block, and the
// block as the page wrote it.
func splitWorkMentions(message string) (body, block string) {
	at := strings.LastIndex(message, workMentionSentinel)
	if at < 0 {
		return message, ""
	}
	return message[:at], message[at:]
}

// botMessageWithSelection gives the bot a message with the selection of the
// person in words.
func botMessageWithSelection(message string) string {
	body, block := splitWorkMentions(message)
	var picks []struct{ Kind, Name string }
	if block == "" || json.Unmarshal([]byte(strings.TrimPrefix(block, workMentionSentinel)), &picks) != nil {
		return body
	}
	var names []string
	for _, p := range picks {
		if (p.Kind == "skill" || p.Kind == "workflow") && p.Name != "" {
			names = append(names, "the "+p.Kind+" "+p.Name)
		}
	}
	if len(names) == 0 {
		return body
	}
	return body + "\n\n(Selected for this request: " + strings.Join(names, ", ") + ".)"
}

// showTaskFiles puts the files that a task run made into the bot chat, so
// the person gets each file under the bot's answer as in a direct chat.
func showTaskFiles(ctx context.Context, emit func(context.Context, any) error, files []doorFile) error {
	for _, f := range files {
		if err := emit(ctx, jsObjOf("type", "artifact", "artifact", jsObjOf("path", f.Path, "label", f.Name))); err != nil {
			return err
		}
	}
	return nil
}

type botTask struct {
	ID, Title, Status, Day string
}

func botTaskLines(tasks []botTask) string {
	lines := make([]string, len(tasks))
	for i, t := range tasks {
		lines[i] = "- task_id " + t.ID + ": " + t.Title + " (" + t.Status + ", " + t.Day + ")"
	}
	return strings.Join(lines, "\n")
}

// botTasks lists the latest tasks that a bot started, from all its chats.
func (a *API) botTasks(ctx context.Context, orgID, botID string) ([]botTask, error) {
	rows, err := a.DB.Query(ctx, `select t.id::text, coalesce(t.title, ''),
			coalesce((select r.status from work_run r where r.thread_id = t.id order by r.created_at desc, r.id desc limit 1), ''),
			to_char(t.created_at at time zone 'UTC', 'YYYY-MM-DD')
		from work_thread t where t.org_id = $1 and t.origin_bot_id = $2::uuid
		order by t.created_at desc, t.id desc limit 8`, orgID, botID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (botTask, error) {
		var t botTask
		err := row.Scan(&t.ID, &t.Title, &t.Status, &t.Day)
		return t, err
	})
}
