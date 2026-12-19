package webfront

import (
	"context"
	"net/http"
	"strings"

	"github.com/open-neko/neko/apps/openneko/internal/gjstore"
)

// OperatorHandler serves the pack, source check, DeepORG import and health
// routes on the web's admin socket. The socket's file mode is the only check, so the
// caller acts as an admin with no user.
func (a *API) OperatorHandler() http.Handler {
	operator := func(serve func(http.ResponseWriter, *http.Request, actor)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			orgID, err := a.OrgID(r.Context())
			if err != nil {
				a.fail(w, r, err)
				return
			}
			serve(w, r, actor{OrgID: orgID, Admin: true})
		}
	}
	mux := http.NewServeMux()
	mux.Handle("GET /admin/packs", operator(a.servePackList))
	mux.Handle("POST /admin/packs/upload", operator(a.packUpload))
	mux.Handle("GET /admin/packs/{packId}/{action}", operator(a.packRead))
	mux.Handle("POST /admin/packs/{packId}/{action}", operator(a.packWrite))
	mux.Handle("POST /admin/sources/check", operator(a.serveSourceCheck))
	mux.Handle("GET /admin/diagnosis", operator(a.serveDiagnosisSections))
	mux.Handle("POST /admin/graphjin/import", operator(a.serveGraphjinImport))
	mux.Handle("GET /admin/graphjin/document", operator(a.serveGraphjinDocument))
	mux.Handle("PUT /admin/graphjin/document", operator(a.serveGraphjinDocumentPut))
	for _, path := range []string{"/health", "/health/scheduler", "/health/security"} {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) { a.serveHealth(w, path, true) })
	}
	return mux
}

func (a *API) serveGraphjinImport(w http.ResponseWriter, r *http.Request, act actor) {
	update, ok := packObjectBody(w, r)
	if !ok {
		return
	}
	ctx := context.WithoutCancel(r.Context())
	if _, err := a.applyPackGraphjinConfig(ctx, packGraphjinUpdate{update: update, actor: "operator", reason: "openneko graphjin import"}); err != nil {
		sendError(w, http.StatusBadRequest, err.Error())
		return
	}
	sendJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// serveGraphjinDocument gives the operator the stored configuration with
// its secrets. The socket is on the server and takes the operator token.
func (a *API) serveGraphjinDocument(w http.ResponseWriter, r *http.Request, _ actor) {
	store, err := a.graphjinStore(r.Context())
	if err != nil {
		sendError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	doc, version, err := store.Read(r.Context())
	if err != nil {
		sendError(w, http.StatusInternalServerError, err.Error())
		return
	}
	sendJSON(w, http.StatusOK, map[string]any{"document": string(doc), "version": version})
}

func (a *API) serveGraphjinDocumentPut(w http.ResponseWriter, r *http.Request, _ actor) {
	raw, err := readPackBody(r, 4<<20)
	if err != nil {
		sendError(w, http.StatusBadRequest, "the request must be JSON of at most 4 MB")
		return
	}
	parsed, err := jsParse(raw)
	body, _ := parsed.(*jsObj)
	if err != nil || body == nil {
		sendError(w, http.StatusBadRequest, "the request must be a JSON object")
		return
	}
	document, _ := body.vals["document"].(string)
	if strings.TrimSpace(document) == "" {
		sendError(w, http.StatusBadRequest, "the document is empty")
		return
	}
	reason, _ := body.vals["reason"].(string)
	if strings.TrimSpace(reason) == "" {
		reason = "edit by the operator"
	}
	applied, err := a.changeGraphjin(context.WithoutCancel(r.Context()), gjstore.Change{Actor: "operator", Reason: reason,
		Edit: func([]byte) ([]byte, error) { return []byte(document), nil }})
	if err != nil {
		sendError(w, http.StatusBadRequest, err.Error())
		return
	}
	sendJSON(w, http.StatusOK, map[string]any{"ok": true, "version": applied.Version, "changed": applied.Changed})
}
