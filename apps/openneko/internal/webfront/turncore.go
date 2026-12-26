package webfront

import (
	"context"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/open-neko/neko/apps/openneko/internal/llm"
)

// agentCoreInput holds what the runner process held: the model keys, the serve socket and
// whether the org's terminal reaches a sandbox.
type agentCoreInput struct {
	Backend                *llm.AxBackendConfig
	Prompt, UserMessage    string
	OrgID, ThreadID, RunID string
	Workspace              agentWorkspace
	BackendState           any
	PackActions            []packActionDescriptor
	GraphjinToolPolicy     string
	NativeDelegationOff    bool
	CoreCards              bool
	CardsOff               bool
	Shell                  bool
	Keys                   map[string]string
	Socket                 string
	Emit                   func(ctx context.Context, event any) error
	Workflow               *workflowCoreInput
	Bot                    *botCoreInput
	FilesEnabled           func() bool
	toolBackend            func(turnBinding) toolBackend
	repairCards            cardRepair
	afterTools             func(*toolServer)
	withoutScriptData      bool
}

// workflowCoreInput is what a workflow turn adds to the core: its run, its
// servers and its limits.
type workflowCoreInput struct {
	WorkflowRunID, ObservationID string
	Servers                      []string
	NetworkHosts                 []string
	TimeoutMs, MaxToolIterations int
	MaxModelCalls                int
	ReasoningEffort              string
}

func (in agentCoreInput) binding() turnBinding {
	if w := in.Workflow; w != nil {
		return turnBinding{OrgID: in.OrgID, ThreadID: in.ThreadID, RunID: in.RunID, Kind: "workflow",
			CardSchema: pick(!in.CardsOff, "rich", ""), SkillsRoot: in.Workspace.SkillsRoot,
			WorkflowRunID: w.WorkflowRunID, ObservationID: w.ObservationID}
	}
	schema := "rich"
	if in.CoreCards {
		schema = "core"
	}
	return turnBinding{OrgID: in.OrgID, ThreadID: in.ThreadID, RunID: in.RunID, Kind: "work",
		GraphjinToolPolicy: in.GraphjinToolPolicy, WantsCards: !in.CardsOff, CardSchema: schema,
		SkillsRoot: in.Workspace.SkillsRoot, PackActions: in.PackActions, MemoryReadOnly: in.Bot != nil}
}

func filesEnabled() bool { return strings.TrimSpace(os.Getenv("OPENNEKO_SERVE_URL")) != "" }

// agentCoreServers is the logical servers runAgentBackend() mounts for a
// work turn, in its order. The pack action server ships only when one action
// is not denied.
func agentCoreServers(in agentCoreInput, packTools int) []string {
	servers := []string{"neko_interaction", "neko_graphjin", "neko_skills", "neko_memory", "neko_guides"}
	files := filesEnabled
	if in.FilesEnabled != nil {
		files = in.FilesEnabled
	}
	if files() {
		servers = append(servers, "neko_files")
	}
	servers = append(servers, "neko_workflow_builder", "neko_rule_builder", "neko_user_manager",
		"neko_channel_manager", "neko_data_source_manager")
	servers = append(servers, "neko_audit")
	if packTools > 0 {
		servers = append(servers, "neko_pack_actions")
	}
	return servers
}

// runAgentCore has the run's tool server answer serve's bridge stream in this process; the
// harness runs skill script queries through it.
func (a *API) runAgentCore(ctx context.Context, in agentCoreInput) (axRunResult, error) {
	b := in.binding()
	if in.Bot != nil {
		b.BotTools = a.botTools(in)
	}
	var be toolBackend
	if in.toolBackend != nil {
		be = in.toolBackend(b)
	} else {
		rt := a.runTools(b)
		rt.events = in.Emit
		be = rt
	}
	var servers []string
	if in.Workflow != nil {
		servers = in.Workflow.Servers
	} else {
		servers = agentCoreServers(in, len(packActionTools(b, be)))
	}
	if in.Bot != nil {
		servers = append(slices.Clone(servers), "neko_door", "neko_bot")
	}
	tools, err := turnTools(b, be, servers)
	if err != nil {
		return axRunResult{}, err
	}
	if in.afterTools != nil {
		in.afterTools(tools)
	}
	pythonPath := ""
	if !in.withoutScriptData {
		call, err := scriptDataCall(b, be)
		if err != nil {
			return axRunResult{}, err
		}
		tools.scriptData = scriptDataTool(call)
		if err := installDataClient(in.Workspace.BinRoot); err != nil {
			return axRunResult{}, err
		}
		pythonPath = in.Workspace.BinRoot
		if p := os.Getenv("PYTHONPATH"); p != "" {
			pythonPath += ":" + p
		}
	}
	ws := in.Workspace
	o := axTurnOptions{
		Prompt: in.Prompt, UserMessage: in.UserMessage, OrgID: in.OrgID, ThreadID: in.ThreadID, Tag: "work " + in.RunID, RunID: in.RunID, RunKind: "work",
		Workspace: &ws, BackendState: in.BackendState, WantsCards: !in.CardsOff, RichCards: !in.CoreCards,
		Servers: servers, Tools: tools, NativeDelegationOff: in.NativeDelegationOff, Shell: in.Shell,
		PythonPath: pythonPath, Keys: in.Keys, Socket: in.Socket, Emit: in.Emit, RepairCards: in.repairCards,
	}
	if o.Door, err = a.keyDoor(in.Socket); err != nil {
		return axRunResult{}, err
	}
	if in.Shell && a.DB != nil {
		if o.EgressHosts, err = a.orgEgressHosts(ctx, in.OrgID); err != nil {
			return axRunResult{}, err
		}
	}
	if o.RepairCards == nil && a.DB != nil {
		o.RepairCards = a.cardRepair(in.OrgID)
	}
	if w := in.Workflow; w != nil {
		o.Tag, o.RunKind, o.NetworkHosts = "workflow "+in.RunID, "workflow", w.NetworkHosts
		if len(w.NetworkHosts) > 0 {
			if tools.webFetch, err = webFetchTool(w.NetworkHosts, in.OrgID, in.RunID); err != nil {
				return axRunResult{}, err
			}
		}
		o.TimeoutMs, o.MaxToolIterations, o.ReasoningEffort = w.TimeoutMs, w.MaxToolIterations, w.ReasoningEffort
		o.MaxModelCalls = w.MaxModelCalls
	}
	if in.Bot == nil {
		return runAx(ctx, in.Backend, o)
	}
	o.Tag = "bot " + in.RunID
	started := time.Now()
	res, err := runAx(ctx, in.Backend, o)
	if in.Bot.browsed.Load() {
		a.recordBotDownloads(context.WithoutCancel(ctx), in.OrgID, in.Bot, started)
	}
	return res, err
}
