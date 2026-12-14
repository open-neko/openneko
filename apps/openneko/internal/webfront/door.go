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

type doorAskInput struct {
	Message  string `json:"message" jsonschema:"the request for the OpenNeko server agent, in plain words"`
	ThreadID string `json:"thread_id,omitempty" jsonschema:"the thread of an earlier answer, to continue that work; leave empty to start new work"`
}

type doorGetRunInput struct {
	RunID string `json:"run_id" jsonschema:"the run id that an earlier call returned"`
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
		Instructions: "OpenNeko is the company's server agent. It reads company data, runs workflows and proposes actions under the company's rules. Use ask for a request in plain words. Each call acts with the rights of the signed-in person.",
	})
	mcp.AddTool(s, &mcp.Tool{Name: "ask",
		Description: "Give a request to the OpenNeko server agent and get its answer. The call streams each step and the answer text as progress while the agent works. To continue earlier work, pass its thread_id."},
		func(ctx context.Context, req *mcp.CallToolRequest, in doorAskInput) (*mcp.CallToolResult, doorRun, error) {
			ctx, stop := endWith(ctx, request)
			defer stop()
			progress, flush := doorProgressTo(ctx, req)
			out, err := a.doorAsk(ctx, act, in.ThreadID, in.Message, progress)
			flush()
			return doorResult(out, err)
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_run",
		Description: "Read the state and the answer of an earlier run, by its run_id."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in doorGetRunInput) (*mcp.CallToolResult, doorRun, error) {
			out, err := a.doorRunState(ctx, act, in.RunID)
			return doorResult(out, err)
		})
	mcp.AddTool(s, &mcp.Tool{Name: "list_workflows",
		Description: "List the OpenNeko workflows that the signed-in person can see."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ doorNoInput) (*mcp.CallToolResult, doorWorkflowList, error) {
			list, err := a.doorWorkflows(ctx, act)
			if err != nil {
				return doorFailure[doorWorkflowList](err)
			}
			return nil, doorWorkflowList{Workflows: list}, nil
		})
	mcp.AddTool(s, &mcp.Tool{Name: "run_workflow",
		Description: "Run one OpenNeko workflow now and get its result. The call streams each step as progress."},
		func(ctx context.Context, req *mcp.CallToolRequest, in doorRunWorkflowInput) (*mcp.CallToolResult, doorRun, error) {
			ctx, stop := endWith(ctx, request)
			defer stop()
			progress, flush := doorProgressTo(ctx, req)
			out, err := a.doorRunWorkflow(ctx, act, in.WorkflowID, in.Message, progress)
			flush()
			return doorResult(out, err)
		})
	return s
}

// doorResult gives the answer as plain text for the caller's model, and the
// ids and the state as structured content.
func doorResult(out doorRun, err error) (*mcp.CallToolResult, doorRun, error) {
	if err != nil {
		return doorFailure[doorRun](err)
	}
	text := out.Answer
	if text == "" {
		text = out.Error
	}
	if text == "" {
		text = "The run has no answer yet."
	}
	text += "\n\n[status: " + out.Status + "; thread_id: " + out.ThreadID + "; run_id: " + out.RunID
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
