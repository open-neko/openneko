package webfront

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strconv"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// doorPath is the MCP endpoint of the server: the door. A caller asks the
// server agent for work through it, with the rights of the signed-in person.
const doorPath = "/api/v1/mcp"

type doorDelegateInput struct {
	Task string `json:"task" jsonschema:"the task or question in plain words, with all the context the agent needs; the agent does not see this conversation"`
}

type doorContinueInput struct {
	TaskID  string `json:"task_id" jsonschema:"the task_id that delegate_task returned"`
	Message string `json:"message" jsonschema:"the next message for the agent: an answer to its question, a correction, or a follow-up request"`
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
	act, err := a.currentActor(r.Context(), r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if act.UserID == "" {
		w.Header().Set("WWW-Authenticate", "Bearer")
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
		Description: "Start a new task for the OpenNeko agent of this company and get its answer. The agent can read the company's data sources and APIs, run analysis, and propose actions; an action that needs approval waits for a person. The agent does not see this conversation, so put all the context it needs in the task. A task can take several minutes; each step and the answer text arrive as progress. The result has a task_id. When the status is needs_input, the answer is a question from the agent: reply with continue_task."},
		func(ctx context.Context, req *mcp.CallToolRequest, in doorDelegateInput) (*mcp.CallToolResult, doorTask, error) {
			ctx, stop := endWith(ctx, request)
			defer stop()
			progress, flush := doorProgressTo(ctx, req)
			out, err := a.doorAsk(ctx, act, "", in.Task, progress)
			flush()
			return doorResult(out, true, err)
		})
	mcp.AddTool(s, &mcp.Tool{Name: "continue_task",
		Description: "Send the next message of a task that delegate_task started: an answer to the agent's question, a correction, or a follow-up request. The agent keeps the earlier messages of the task, so do not repeat them. Use delegate_task for work on a new subject."},
		func(ctx context.Context, req *mcp.CallToolRequest, in doorContinueInput) (*mcp.CallToolResult, doorTask, error) {
			if in.TaskID == "" {
				return doorFailure[doorTask](doorRefusal("task_id is required; start new work with delegate_task"))
			}
			ctx, stop := endWith(ctx, request)
			defer stop()
			progress, flush := doorProgressTo(ctx, req)
			out, err := a.doorAsk(ctx, act, in.TaskID, in.Message, progress)
			flush()
			return doorResult(out, true, err)
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_task_result",
		Description: "Read the state and the latest answer of a task by its task_id. Use it to look at a task again, for example to see if an approval still waits."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in doorTaskInput) (*mcp.CallToolResult, doorTask, error) {
			out, err := a.doorTaskState(ctx, act, in.TaskID)
			return doorResult(out, true, err)
		})
	mcp.AddTool(s, &mcp.Tool{Name: "list_workflows",
		Description: "List the workflows that this person can see in OpenNeko. A workflow is a saved job that OpenNeko can repeat, for example a daily stock report. The result has the id, the name and the description of each one."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ doorNoInput) (*mcp.CallToolResult, doorWorkflowList, error) {
			list, err := a.doorWorkflows(ctx, act)
			if err != nil {
				return doorFailure[doorWorkflowList](err)
			}
			return nil, doorWorkflowList{Workflows: list}, nil
		})
	mcp.AddTool(s, &mcp.Tool{Name: "run_workflow",
		Description: "Run one workflow now, by its id from list_workflows, and get its result. A run can take several minutes; each step arrives as progress."},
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
	out := doorTask{Status: run.Status, Answer: run.Answer, Error: run.Error, WaitingApprovals: run.WaitingApprovals}
	if task {
		out.TaskID = run.ThreadID
	}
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
	if out.WaitingApprovals > 0 {
		text += "; approvals that wait: " + strconv.Itoa(out.WaitingApprovals)
	}
	text += "]"
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, out, nil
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
