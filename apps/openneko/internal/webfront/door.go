package webfront

import (
	"context"
	"errors"
	"log"
	"net/http"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// doorPath is the MCP endpoint of the server: the door. A caller asks the
// server agent for work through it, with the rights of the signed-in person.
const doorPath = "/api/v1/mcp"

type doorDelegateInput struct {
	Task string `json:"task" jsonschema:"the task or question in plain words"`
}

type doorContinueInput struct {
	TaskID  string `json:"task_id" jsonschema:"the task_id that delegate_task returned"`
	Message string `json:"message" jsonschema:"the next message for the agent"`
}

type doorTaskInput struct {
	TaskID string `json:"task_id" jsonschema:"the task_id that delegate_task returned"`
}

// doorTask is the result of a tool call that does work. A task is one
// server thread; TaskID is empty for a workflow run, which has no thread
// that the caller can continue.
type doorTask struct {
	TaskID           string `json:"task_id,omitempty"`
	Status           string `json:"status"`
	Answer           string `json:"answer,omitempty"`
	Error            string `json:"error,omitempty"`
	WaitingApprovals int    `json:"waiting_approvals"`
	// Actions are the actions that the agent proposed in this task, each
	// with its state under the company's rules.
	Actions []doorAction `json:"actions,omitempty"`
	// Cards are the cards that the chat shows under the answer of a bot.
	Cards []any `json:"cards,omitempty"`
	// Files are the files that the agent made in this task.
	Files []doorFile `json:"files,omitempty"`
}

type doorRunWorkflowInput struct {
	WorkflowID string `json:"workflow_id" jsonschema:"the id of a workflow from list_workflows"`
	Message    string `json:"message,omitempty" jsonschema:"an optional note for this run"`
}

type doorWorkflowList struct {
	Workflows []doorWorkflow `json:"workflows"`
}

type doorNoInput struct{}

// door answers one MCP request. Each request gets its own server, bound to
// the person behind the request.
func (a *API) door(w http.ResponseWriter, r *http.Request) {
	if packKeyBearer.MatchString(r.Header.Get("Authorization")) {
		a.packDoor(w, r)
		return
	}
	act, err := a.currentActor(r.Context(), r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if act.UserID == "" {
		w.Header().Set("WWW-Authenticate", doorChallenge(a.publicBaseURL(r), r.Header.Get("Authorization") != ""))
		sendError(w, http.StatusUnauthorized, "sign in first")
		return
	}
	a.doorOnce.Do(func() {
		a.doorHandler = mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
			act, err := a.currentActor(r.Context(), r)
			if err != nil || act.UserID == "" {
				return nil
			}
			return a.doorServer(act, r.Context())
		}, &mcp.StreamableHTTPOptions{Stateless: true, CrossOriginProtection: http.NewCrossOriginProtection()})
	})
	a.doorHandler.ServeHTTP(w, r)
}

// doorServer makes the server of one request. A tool call ends when the
// request ends, so a caller that goes away stops its run.
func (a *API) doorServer(act actor, request context.Context) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "openneko", Version: a.Version}, &mcp.ServerOptions{
		Instructions: "OpenNeko runs the agent of this company. The agent reads the company's data sources and APIs, runs analysis and workflows, and proposes actions under the company's rules. Start new work with delegate_task. Send the next message of the same work with continue_task. Each call acts with the rights of the signed-in person.",
	})
	mcp.AddTool(s, &mcp.Tool{Name: "delegate_task",
		Description: "Start a new task for the OpenNeko agent of this company and get its answer. The agent reads the company's data sources and APIs, runs analysis, and proposes actions; an action that needs approval under the company's rules waits for an approver in OpenNeko. A task can take several minutes. The result has a task_id and the state of each action. If the agent asks a question, reply with continue_task."},
		func(ctx context.Context, req *mcp.CallToolRequest, in doorDelegateInput) (*mcp.CallToolResult, doorTask, error) {
			ctx, stop := endWith(ctx, request)
			defer stop()
			progress, flush := doorProgressTo(ctx, req)
			out, err := a.doorAsk(ctx, act, "", in.Task, doorOrigin{}, progress)
			flush()
			return doorResult(out, true, err)
		})
	mcp.AddTool(s, &mcp.Tool{Name: "continue_task",
		Description: "Send the next message of a task that delegate_task started: an answer to the agent's question, a correction, or a follow-up. The agent keeps the earlier messages of the task."},
		func(ctx context.Context, req *mcp.CallToolRequest, in doorContinueInput) (*mcp.CallToolResult, doorTask, error) {
			if in.TaskID == "" {
				return doorFailure[doorTask](doorRefusal("task_id is required; start new work with delegate_task"))
			}
			ctx, stop := endWith(ctx, request)
			defer stop()
			progress, flush := doorProgressTo(ctx, req)
			out, err := a.doorAsk(ctx, act, in.TaskID, in.Message, doorOrigin{}, progress)
			flush()
			return doorResult(out, true, err)
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_task_result",
		Description: "Read the state, the latest answer and the state of each action of a task by its task_id."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in doorTaskInput) (*mcp.CallToolResult, doorTask, error) {
			out, err := a.doorTaskState(ctx, act, in.TaskID, "")
			return doorResult(out, true, err)
		})
	mcp.AddTool(s, &mcp.Tool{Name: "list_workflows",
		Description: "List the workflows that this person can see in OpenNeko. A workflow is a saved job that OpenNeko can repeat."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ doorNoInput) (*mcp.CallToolResult, doorWorkflowList, error) {
			list, err := a.doorWorkflows(ctx, act)
			if err != nil {
				return doorFailure[doorWorkflowList](err)
			}
			return nil, doorWorkflowList{Workflows: list}, nil
		})
	mcp.AddTool(s, &mcp.Tool{Name: "run_workflow",
		Description: "Run one workflow now, by its id from list_workflows, and get its result. A run can take several minutes."},
		func(ctx context.Context, req *mcp.CallToolRequest, in doorRunWorkflowInput) (*mcp.CallToolResult, doorTask, error) {
			ctx, stop := endWith(ctx, request)
			defer stop()
			progress, flush := doorProgressTo(ctx, req)
			out, err := a.doorRunWorkflow(ctx, act, in.WorkflowID, in.Message, progress)
			flush()
			return doorResult(out, false, err)
		})
	return s
}

// doorResult gives the answer as plain text for the caller's model, and the
// same facts as structured content. A workflow run is not a task that the
// caller can continue, so it gets no task_id.
func doorResult(run doorRun, task bool, err error) (*mcp.CallToolResult, doorTask, error) {
	if err != nil {
		return doorFailure[doorTask](err)
	}
	out := doorTask{Status: run.Status, Answer: run.Answer, Error: run.Error, WaitingApprovals: run.WaitingApprovals, Actions: run.Actions}
	if task {
		out.TaskID = run.ThreadID
	}
	text := doorTaskText(out)
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, out, nil
}

// doorTaskText is a task result as text for a model.
func doorTaskText(out doorTask) string {
	text := out.Answer
	if text == "" {
		text = out.Error
	}
	if text == "" {
		text = "The task has no answer yet."
	}
	text += "\n\n[status: " + out.Status
	if out.TaskID != "" {
		text += "; task_id: " + out.TaskID
	}
	text += "]"
	for _, act := range out.Actions {
		text += "\n\n[action: " + act.Request + "; state: " + act.Status
		if act.Reason != "" {
			text += "; reason: " + act.Reason
		}
		text += "]"
		if act.Summary != "" {
			text += "\n" + act.Summary
		}
		for _, line := range act.Details {
			text += "\n- " + line
		}
		for _, flag := range act.Flags {
			text += "\n! " + flag
		}
	}
	return text
}

// doorFailure turns a refusal into a tool error that the caller's model can
// read. Any other error stays inside the server.
func doorFailure[T any](err error) (*mcp.CallToolResult, T, error) {
	var zero T
	var refusal doorRefusal
	text := "OpenNeko could not finish this request."
	if errors.As(err, &refusal) {
		text = string(refusal)
	} else {
		log.Printf("[door] %v", err)
	}
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: text}}}, zero, nil
}

// doorProgressTo sends the events of a run to the caller as MCP progress
// messages, when the caller gave a progress token. Step lines go at once.
// Answer text goes in whole lines; flush sends the last part.
func doorProgressTo(ctx context.Context, req *mcp.CallToolRequest) (progress doorProgress, flush func()) {
	token := req.Params.GetProgressToken()
	if token == nil || req.Session == nil {
		return nil, func() {}
	}
	var mu sync.Mutex
	var lines doorLines
	count := 0.0
	send := func(text string) {
		if text == "" {
			return
		}
		count++
		_ = req.Session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{ProgressToken: token, Progress: count, Message: text})
	}
	progress = func(kind, text string) {
		mu.Lock()
		defer mu.Unlock()
		switch kind {
		case "status":
			send(lines.rest())
			send(text)
		case "answer":
			send(lines.add(text))
		case "answer_reset":
			lines.rest()
		}
	}
	return progress, func() {
		mu.Lock()
		defer mu.Unlock()
		send(lines.rest())
	}
}

// endWith returns a context that ends when ctx or other ends.
func endWith(ctx, other context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(other, cancel)
	return ctx, func() { stop(); cancel() }
}
