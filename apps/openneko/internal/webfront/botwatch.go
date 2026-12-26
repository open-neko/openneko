package webfront

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// A bot watches workflows and keeps the rules of its person. A watch is a
// subscription that the bot owns. A rule is plain words: what the bot may
// do with no question ("go_ahead") and what it must ask first ("ask_first").

const (
	botMaxWatches   = 20
	botMaxRules     = 30
	botRuleMaxChars = 500
)

type botRule struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Text string `json:"text"`
}

type botWatched struct {
	WorkflowID string `json:"workflowId"`
	Workflow   string `json:"workflow"`
}

func (a *API) botRules(ctx context.Context, botID string) ([]botRule, error) {
	rows, err := a.DB.Query(ctx, `select id::text, kind, text from bot_rule where bot_id = $1::uuid order by created_at, id`, botID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (botRule, error) {
		var r botRule
		return r, row.Scan(&r.ID, &r.Kind, &r.Text)
	})
}

func (a *API) botWatches(ctx context.Context, botID string) ([]botWatched, error) {
	rows, err := a.DB.Query(ctx, `select w.id::text, w.name from subscription s
		join workflow_definition w on w.org_id = s.org_id and w.id::text = s.filter->>'workflow_id'
		where s.bot_id = $1::uuid and s.enabled order by s.created_at, s.id`, botID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[botWatched])
}

func hasGoAhead(rules []botRule) bool {
	for _, r := range rules {
		if r.Kind == "go_ahead" {
			return true
		}
	}
	return false
}

type botWaitingAction struct {
	ID      string   `json:"action_id"`
	Request string   `json:"request"`
	Summary string   `json:"summary,omitempty"`
	Details []string `json:"details,omitempty"`
	Flags   []string `json:"flags,omitempty"`
}

// waitingActions lists the action requests that wait for approval and that
// act can see, newest first.
func (a *API) waitingActions(ctx context.Context, act actor) ([]botWaitingAction, error) {
	rows, err := a.DB.Query(ctx, `select `+actionRequestColumns+` from action_request
		where org_id = $1 and status = 'pending_approval' order by created_at desc limit 50`, act.OrgID)
	if err != nil {
		return nil, err
	}
	found, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (actionRequestOut, error) { return scanActionRequest(row) })
	if err != nil {
		return nil, err
	}
	visible, err := a.actionRecordVisibility(ctx, act, runIDsOf(found))
	if err != nil {
		return nil, err
	}
	out := []botWaitingAction{}
	var env *approvalEnv
	for _, q := range found {
		if (q.Kind == "source_config_admin" && !act.Admin) || !visible(q.Kind, q.Scope, deref(q.WorkflowRunID)) {
			continue
		}
		if env == nil {
			e := a.approvalEnv(ctx, act.OrgID)
			env = &e
		}
		payload, _ := jsParse(q.Payload)
		facts := buildApprovalFacts(q.Kind, payload, *env)
		out = append(out, botWaitingAction{ID: q.ID, Request: facts.Headline, Summary: deref(q.Summary), Details: facts.Lines, Flags: facts.Flags})
	}
	return out, nil
}

// botDecide approves or rejects one action request as the bot's person. An
// approval that needs the person's passkey stays with the person. In a turn
// that an event started, the bot approves only when it holds a go_ahead rule.
func (a *API) botDecide(ctx context.Context, act actor, botID string, wake bool, id, decision, reason string) (string, error) {
	if decision != "approve" && decision != "reject" {
		return "", doorRefusal("decision must be approve or reject")
	}
	if !isUUID(id) {
		return "", doorRefusal("no such action")
	}
	q, err := scanActionRequest(a.DB.QueryRow(ctx, `select `+actionRequestColumns+` from action_request where org_id = $1 and id = $2`, act.OrgID, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return "", doorRefusal("no such action")
	}
	if err != nil {
		return "", err
	}
	if ok, err := a.visibleActionRequest(ctx, act, q); err != nil || !ok {
		if err != nil {
			return "", err
		}
		return "", doorRefusal("no such action")
	}
	if decision == "approve" {
		var passkey bool
		if err := a.DB.QueryRow(ctx, `select exists (select 1 from app_passkey where org_id = $1 and user_id = $2)`,
			act.OrgID, act.UserID).Scan(&passkey); err != nil {
			return "", err
		}
		if passkey {
			return "", doorRefusal("this approval needs the passkey of your person; they approve it in OpenNeko")
		}
		if wake {
			rules, err := a.botRules(ctx, botID)
			if err != nil {
				return "", err
			}
			if !hasGoAhead(rules) {
				return "", doorRefusal("you hold no go_ahead rule; ask your person to approve this action")
			}
		}
	}
	var why *string
	if reason = jsTrim(reason); reason != "" {
		why = &reason
	}
	status, err := a.applyDecision(ctx, act, "bot", id, decision, why)
	var refused *decisionError
	if errors.As(err, &refused) {
		return "", doorRefusal(refused.message)
	}
	return status, err
}

// showApproval puts the approval card of one waiting action into the bot
// chat, where the bot's person decides it.
func (a *API) showApproval(ctx context.Context, emit func(context.Context, any) error, act actor, id string) error {
	if emit == nil {
		return nil
	}
	if !isUUID(id) {
		return doorRefusal("no such action")
	}
	q, err := scanActionRequest(a.DB.QueryRow(ctx, `select `+actionRequestColumns+` from action_request where org_id = $1 and id = $2`, act.OrgID, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return doorRefusal("no such action")
	}
	if err != nil {
		return err
	}
	if ok, err := a.visibleActionRequest(ctx, act, q); err != nil || !ok || q.Status != "pending_approval" {
		if err != nil {
			return err
		}
		return doorRefusal("no such waiting action")
	}
	payload, _ := jsParse(q.Payload)
	facts := buildApprovalFacts(q.Kind, payload, a.approvalEnv(ctx, act.OrgID))
	return emit(ctx, jsObjOf("type", "action_request_emit", "action_request_id", q.ID, "kind", q.Kind, "scope", q.Scope,
		"decision", "pending_approval", "summary", deref(q.Summary), "intent", deref(q.Summary), "facts", jsFromGo(facts)))
}

func botJSON(v any, err error) (toolResult, error) {
	var refusal doorRefusal
	if errors.As(err, &refusal) {
		return toolResult{text: string(refusal), isError: true}, nil
	}
	if err != nil {
		return toolResult{}, err
	}
	text, err := json.Marshal(v)
	return toolResult{text: string(text)}, err
}

// botOwnTools are the tools of a bot for its watches, its rules and the
// actions that wait for its person.
func (a *API) botOwnTools(in agentCoreInput) []toolDef {
	botID, orgID := in.Bot.BotID, in.OrgID
	person := func(ctx context.Context) (actor, error) {
		act, err := a.runEntitlement(ctx, orgID, in.Bot.Actor, "")
		if err == nil && act.UserID == "" {
			err = doorRefusal("this bot has no person")
		}
		return act, err
	}
	findWorkflow := func(ctx context.Context, ref string) (doorWorkflow, error) {
		act, err := person(ctx)
		if err != nil {
			return doorWorkflow{}, err
		}
		list, err := a.doorWorkflows(ctx, act)
		if err != nil {
			return doorWorkflow{}, err
		}
		ref = jsTrim(ref)
		for _, w := range list {
			if w.ID == ref || strings.EqualFold(w.Name, ref) {
				return w, nil
			}
		}
		return doorWorkflow{}, doorRefusal("no workflow with that id or name; read the list with mcp_neko_workflow_builder_list_workflows")
	}
	const result = " The result's content[0] is JSON text; read it with JSON.parse."
	return []toolDef{
		{server: "neko_bot", name: "follow_workflow",
			description: "Follow a workflow that is not yours, by its id or name. Each new output of it comes to your inbox." + result,
			props:       []toolProp{strProp("workflow", 1, 200, true)},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				w, err := findWorkflow(ctx, stringArg(args, "workflow"))
				if err != nil {
					return botJSON(nil, err)
				}
				var count int
				var watched, held bool
				if err := a.DB.QueryRow(ctx, `select count(*), coalesce(bool_or(filter->>'workflow_id' = $2), false),
					exists (select 1 from workflow_definition where id::text = $2 and bot_id = $1::uuid)
					from subscription where bot_id = $1::uuid`, botID, w.ID).Scan(&count, &watched, &held); err != nil {
					return toolResult{}, err
				}
				if held {
					return botJSON(nil, doorRefusal("this routine is yours: its results come to your inbox already"))
				}
				if !watched {
					if count >= botMaxWatches {
						return botJSON(nil, doorRefusal("you follow the most workflows that a bot can follow; stop one first"))
					}
					filter, _ := json.Marshal(map[string]string{"workflow_id": w.ID, "after": time.Now().UTC().Format(time.RFC3339Nano)})
					if _, err := a.DB.Exec(ctx, `insert into subscription (org_id, bot_id, source_kind, filter)
						values ($1, $2::uuid, 'workflow_output', $3::jsonb)`, orgID, botID, string(filter)); err != nil {
						return toolResult{}, err
					}
				}
				return botJSON(map[string]any{"watching": w.Name, "workflow_id": w.ID}, nil)
			}},
		{server: "neko_bot", name: "stop_follow",
			description: "Stop to follow a workflow, by its id or name." + result,
			props:       []toolProp{strProp("workflow", 1, 200, true)},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				ref := jsTrim(stringArg(args, "workflow"))
				tag, err := a.DB.Exec(ctx, `delete from subscription s where s.bot_id = $1::uuid and (s.filter->>'workflow_id' = $2
					or exists (select 1 from workflow_definition w where w.org_id = s.org_id and w.id::text = s.filter->>'workflow_id'
						and lower(w.name) = lower($2)))`, botID, ref)
				if err != nil {
					return toolResult{}, err
				}
				if tag.RowsAffected() == 0 {
					return botJSON(nil, doorRefusal("you do not follow that workflow"))
				}
				return botJSON(map[string]any{"stopped": true}, nil)
			}},
		{server: "neko_bot", name: "run_routine",
			description: "Run one of your routines now, by its workflow id or name. The run works in the background, and you report its result when it ends.",
			props:       []toolProp{strProp("routine", 1, 200, true)},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				ref := jsTrim(stringArg(args, "routine"))
				var id, name string
				err := a.DB.QueryRow(ctx, `select id::text, name from workflow_definition where org_id = $1 and bot_id = $2::uuid
					and status <> 'done' and (id::text = $3 or lower(name) = lower($3)) order by (id::text = $3) desc limit 1`, in.OrgID, botID, ref).Scan(&id, &name)
				if errors.Is(err, pgx.ErrNoRows) {
					return botJSON(nil, doorRefusal("you hold no routine with that id or name"))
				}
				if err != nil {
					return toolResult{}, err
				}
				if err := a.ensureHostConfigProvisioned(ctx, in.OrgID); err != nil {
					return toolResult{}, err
				}
				payload := jsObjOf("userMessage", nil, "askedInChat", true)
				p, err := a.prepareWorkflowRun(ctx, in.OrgID, id, "manual", payload, workflowRunOrigin{})
				if err != nil {
					return botJSON(nil, doorRefusal(err.Error()))
				}
				o := workflowTurnOptions{Workflow: p.workflow, WorkflowRunID: p.workflowRunID, TriggerKind: "manual", ThreadID: p.threadID,
					RunID: p.runID, TriggerPayload: payload, Mode: "live", resolve: a.turnResolve, runCore: a.turnCore}
				if _, err := a.startWorkflowRun(ctx, in.OrgID, o); err != nil {
					return toolResult{}, err
				}
				return botJSON(map[string]any{"started": name,
					"note": "tell your person in one sentence that it runs now and that you report the result in this chat when it ends; then end your turn"}, nil)
			}},
		{server: "neko_bot", name: "save_rule",
			description: "Save a standing rule from your person in plain words. kind is go_ahead (do it with no question) or ask_first (ask before you do it)." + result,
			props:       []toolProp{{name: "kind", typ: "string", enum: []string{"go_ahead", "ask_first"}, required: true}, strProp("text", 1, botRuleMaxChars, true)},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				kind, text := stringArg(args, "kind"), jsTrim(stringArg(args, "text"))
				if (kind != "go_ahead" && kind != "ask_first") || text == "" {
					return botJSON(nil, doorRefusal("kind must be go_ahead or ask_first, and text must say the rule"))
				}
				var id string
				err := a.DB.QueryRow(ctx, `select id::text from bot_rule where bot_id = $1::uuid and kind = $2 and lower(text) = lower($3) limit 1`,
					botID, kind, text).Scan(&id)
				if err == nil {
					return botJSON(map[string]any{"rule_id": id}, nil)
				}
				if !errors.Is(err, pgx.ErrNoRows) {
					return toolResult{}, err
				}
				var count int
				if err := a.DB.QueryRow(ctx, `select count(*) from bot_rule where bot_id = $1::uuid`, botID).Scan(&count); err != nil {
					return toolResult{}, err
				}
				if count >= botMaxRules {
					return botJSON(nil, doorRefusal("you hold the most rules that a bot can hold; remove one first"))
				}
				err = a.DB.QueryRow(ctx, `insert into bot_rule (org_id, bot_id, kind, text) values ($1, $2::uuid, $3, $4) returning id::text`,
					orgID, botID, kind, text).Scan(&id)
				return botJSON(map[string]any{"rule_id": id}, err)
			}},
		{server: "neko_bot", name: "remove_rule",
			description: "Remove one of your rules by its rule_id." + result,
			props:       []toolProp{strProp("rule_id", 1, 64, true)},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				id := jsTrim(stringArg(args, "rule_id"))
				if !isUUID(id) {
					return botJSON(nil, doorRefusal("no such rule"))
				}
				tag, err := a.DB.Exec(ctx, `delete from bot_rule where bot_id = $1::uuid and id = $2::uuid`, botID, id)
				if err == nil && tag.RowsAffected() == 0 {
					err = doorRefusal("no such rule")
				}
				return botJSON(map[string]any{"removed": true}, err)
			}},
		{server: "neko_bot", name: "list_waiting_actions",
			description: "List the actions that wait for approval and that your person can see, each with its action_id and its facts." + result,
			call: func(ctx context.Context, _ *jsObj) (toolResult, error) {
				act, err := person(ctx)
				if err != nil {
					return botJSON(nil, err)
				}
				list, err := a.waitingActions(ctx, act)
				return botJSON(map[string]any{"actions": list}, err)
			}},
		{server: "neko_bot", name: "show_action",
			description: "Show your person the approval card of one waiting action, by its action_id, so they decide it in this chat." + result,
			props:       []toolProp{strProp("action_id", 1, 64, true)},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				act, err := person(ctx)
				if err != nil {
					return botJSON(nil, err)
				}
				return botJSON(map[string]any{"shown": true}, a.showApproval(ctx, in.Emit, act, jsTrim(stringArg(args, "action_id"))))
			}},
		{server: "neko_bot", name: "decide_action",
			description: "Approve or reject one waiting action for your person, by its action_id. decision is approve or reject." + result,
			props: []toolProp{strProp("action_id", 1, 64, true), {name: "decision", typ: "string", enum: []string{"approve", "reject"}, required: true},
				strProp("reason", 0, 500, false)},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				act, err := person(ctx)
				if err != nil {
					return botJSON(nil, err)
				}
				if in.Bot.AskFirst && stringArg(args, "decision") == "approve" {
					return botJSON(nil, doorRefusal("this goal asks first: say what you propose and ask your person to approve the action"))
				}
				status, err := a.botDecide(ctx, act, botID, in.Bot.Wake, jsTrim(stringArg(args, "action_id")),
					stringArg(args, "decision"), stringArg(args, "reason"))
				return botJSON(map[string]any{"status": status}, err)
			}},
	}
}
