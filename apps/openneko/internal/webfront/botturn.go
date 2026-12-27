package webfront

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
)

// A bot turn is one answer of a bot in its own chat. It is a turn of the
// company agent, as the bot's person, with the bot's own tools and prompt
// added.

type botCoreInput struct {
	BotID string
	Actor runActorRow
	// Wake marks a turn that an event started, with no message of the person.
	Wake bool
	// browsed is set when the turn used the browser of the computer.
	browsed atomic.Bool
	// reacted is set when the bot reacted to the message of its person.
	reacted atomic.Bool
}

func (tc *turnContext) botCore() *botCoreInput {
	if !tc.BotTurn || tc.Bot == nil {
		return nil
	}
	return &botCoreInput{BotID: tc.Bot.ID, Actor: tc.Actor, Wake: tc.BotWake}
}

type botPromptInput struct {
	// NightClock is the hour of the person when it is night for them.
	NightClock                       string
	Bot                              threadBot
	Person, Company                  string
	Messages                         []promptMessage
	CurrentUserMessage, PriorSummary string
	// Event is the output that woke the bot. It is data, with no message.
	Event    string
	Rules    []botRule
	Watches  []botWatched
	Notes    []botNote
	Routines []heldRoutine
	Goals    []botGoal
	// Tasks are the latest tasks that the bot gave the company agent.
	Tasks    []botTask
	JobTitle string
	Now      string
	// Group holds the bots of the group chat. Named marks a turn that a
	// message started by @name with no message to this bot alone.
	// SetupOpen is true for the default bot of an admin while the setup of
	// the install is not finished. SetupStart is the turn that begins it.
	SetupOpen, SetupStart bool
	Group                 []chatBot
	Named                 bool
	// NamedBy is the bot that wrote the message that names this bot, or "".
	NamedBy string
	// Computer is true when the bot has a computer.
	Computer bool
	// Reply is the message that the person's message replies to.
	Reply     *botReply
	Reactions []botReaction
	// Inbox is the results that came in since the last turn of the bot.
	Inbox string
}

// botHead is the part of a bot prompt that the company agent's prompt does
// not have: the bot's own work rules, its job, its notes, routines and goals.
func botHead(in botPromptInput) string {
	job := ""
	if instructions := jsTrim(in.Bot.Instructions); instructions != "" {
		job = section("bot_job", "instructions", instructions)
	}
	person := orDefault(knownPersonName(in.Person), "the operator")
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
		job += "\n\n" + section("bot_routines", "lines", heldRoutineLines(in.Routines))
	}
	if len(in.Goals) > 0 {
		job += "\n\n" + section("bot_goals", "lines", botGoalLines(in.Goals, person))
	}
	if len(in.Tasks) > 0 {
		job += "\n\n" + section("bot_tasks", "lines", botTaskLines(in.Tasks))
	}
	if len(in.Notes) > 0 {
		job += "\n\n" + section("bot_memory", "person", person, "lines", botNoteLines(in.Notes))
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
	if in.SetupOpen {
		job = section("bot_setup", "person", person) + "\n\n" + job
	}
	head := section("bot_turn", "name", in.Bot.Name, "person", person,
		"company", orDefault(in.Company, "the company"), "job", jsTrim(job), "now", in.Now)
	return strings.ReplaceAll(head, "\n\n\n\n", "\n\n")
}

// botHolder is what the background run of a routine reads of the bot that
// holds it: the job, the standing rules and the notes.
func botHolder(in botPromptInput) string {
	person := orDefault(knownPersonName(in.Person), "the operator")
	job := ""
	if instructions := jsTrim(in.Bot.Instructions); instructions != "" {
		job = section("bot_job", "instructions", instructions)
	}
	if len(in.Rules) > 0 {
		lines := make([]string, len(in.Rules))
		for i, r := range in.Rules {
			lines[i] = "- [" + r.Kind + "] " + r.Text
		}
		job += "\n\n" + section("bot_rules", "person", person, "lines", strings.Join(lines, "\n"))
	}
	if len(in.Notes) > 0 {
		job += "\n\n" + section("bot_memory", "person", person, "lines", botNoteLines(in.Notes))
	}
	return section("workflow_holder", "name", in.Bot.Name, "person", person, "company", orDefault(in.Company, "the company"), "job", jsTrim(job))
}

// botRole says who the bot is and for whom it works.
func botRole(in botPromptInput, backend string) string {
	return section("bot_role", "name", in.Bot.Name, "person", orDefault(in.Person, "the operator"),
		"company", orDefault(in.Company, "the company"), "backend", backend)
}

// botBody is the end of a bot prompt: the chat so far, then the message or
// the event that started the turn.
func botBody(in botPromptInput) string {
	summary := ""
	if in.PriorSummary != "" {
		summary = "[Earlier conversation summary]\n" + in.PriorSummary + "\n\n"
	}
	person := orDefault(knownPersonName(in.Person), "the operator")
	var body string
	switch {
	case in.SetupStart:
		body = section("bot_setup_start", "person", person)
	case in.Named && in.NamedBy != "":
		body = section("bot_named_by_bot", "summaryBlock", summary, "transcript_lines", formatTranscript(in.Messages),
			"person", person, "author", in.NamedBy)
	case in.Named:
		body = section("bot_named", "summaryBlock", summary, "transcript_lines", formatTranscript(in.Messages), "person", person)
	case in.Event != "":
		body = section("bot_wake", "summaryBlock", summary, "transcript_lines", formatTranscript(in.Messages),
			"event", in.Event, "person", person)
	default:
		body = section("transcript", "summaryBlock", summary,
			"transcript_lines", formatTranscript(in.Messages), "currentUserMessage", in.CurrentUserMessage)
		if in.Inbox != "" {
			body += section("bot_inbox", "person", person, "items", in.Inbox)
		}
	}
	return body + botFeedbackSections(in)
}

func (a *API) botPromptNames(ctx context.Context, orgID, userID string) (person, company string, err error) {
	err = noRows(a.DB.QueryRow(ctx, `select coalesce(nullif(u.name, ''), u.email, ''), o.name
		from organization o left join app_user u on u.org_id = o.id and u.id = $2 where o.id = $1`, orgID, userID).Scan(&person, &company))
	return person, company, err
}

// personZone is the time zone that the browser of a person last reported.
func (a *API) personZone(ctx context.Context, orgID, userID string) (string, error) {
	var zone string
	err := noRows(a.DB.QueryRow(ctx, `select coalesce(time_zone, '') from app_user where org_id = $1 and id = $2`, orgID, userID).Scan(&zone))
	return zone, err
}

// keepPersonZone stores the time zone of a person when it names a real zone.
func (a *API) keepPersonZone(ctx context.Context, act actor, zone string) error {
	if act.UserID == "" || !realZone(zone) {
		return nil
	}
	_, err := a.DB.Exec(ctx, `update app_user set time_zone = $3 where org_id = $1 and id = $2 and time_zone is distinct from $3`, act.OrgID, act.UserID, zone)
	return err
}

func realZone(zone string) bool {
	if zone == "" || zone == "Local" || len(zone) > 64 {
		return false
	}
	_, err := time.LoadLocation(zone)
	return err == nil
}

// personClock is the time as a bot reads it: the weekday, the date and the
// hour of its person, or UTC when the zone of the person is not known.
func personClock(now time.Time, zone string) string {
	if realZone(zone) {
		if loc, err := time.LoadLocation(zone); err == nil {
			local := now.In(loc)
			part := map[string]string{"night": ", late at night", "dawn": ", early in the morning", "day": "", "dusk": ", in the evening"}[homeDaypart(local)]
			return local.Format("Monday 2006-01-02 15:04") + ", the local time of " + zone + part
		}
	}
	return now.UTC().Format("Monday 2006-01-02 15:04 UTC")
}

// botTools are the tools that a bot turn adds to the tools of the company
// agent: the bot's own tools, and the two door tools that read a task from
// before the bot did its work itself.
func (a *API) botTools(in agentCoreInput) []toolDef {
	return slices.Concat(a.botDoorTools(in), a.botOwnTools(in), a.botReactTools(in), a.botMemoryTools(in), a.botGoalTools(in), a.botComputerTools(in), a.botSetupTools(in))
}

// botDoorTools read a task that the bot gave the company agent before it
// did its work itself. Each call acts as the bot's person.
func (a *API) botDoorTools(in agentCoreInput) []toolDef {
	person := func(ctx context.Context) (actor, error) {
		act, err := a.runEntitlement(ctx, in.OrgID, in.Bot.Actor, "")
		if err == nil && act.UserID == "" {
			err = doorRefusal("this bot has no person")
		}
		return act, err
	}
	var showMu sync.Mutex
	shown := map[string]bool{}
	return []toolDef{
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
			description: "Read the state, the latest answer and the state of each action of a task by its task_id. The result is JSON text with task_id, status, answer and actions.",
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
