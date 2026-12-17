package webfront

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const botFilesLimit = 200

var mediaExt = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true}

type botFile struct {
	Name      string `json:"name"`
	Href      string `json:"href"`
	Kind      string `json:"kind"`
	From      string `json:"from"`
	SizeBytes int64  `json:"sizeBytes"`
	At        string `json:"at"`
}

func newBotFile(path, from string, info os.FileInfo, at time.Time) botFile {
	kind := "file"
	if mediaExt[strings.ToLower(filepath.Ext(path))] {
		kind = "media"
	}
	segments := strings.Split(path, "/")
	for i, s := range segments {
		segments[i] = url.PathEscape(s)
	}
	return botFile{Name: filepath.Base(path), Href: "/api/v1/work/files/" + strings.Join(segments, "/"), Kind: kind, From: from,
		SizeBytes: info.Size(), At: jsTime(at)}
}

// botFiles is GET /api/v1/bots/{botId}/files: the files that the bot and
// its tasks wrote, and the files that the person attached in its chat,
// newest first.
func (a *API) botFiles(w http.ResponseWriter, r *http.Request) {
	act, ok := a.botActor(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	b, err := a.ownBot(ctx, act, r.PathValue("botId"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if b == nil {
		sendError(w, http.StatusNotFound, "not found")
		return
	}
	roots, err := orgWorkspace(act.OrgID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	files := []botFile{}
	rows, err := a.DB.Query(ctx, `select e.run_id::text, e.payload->'artifact'->>'path', e.created_at
		from work_run_event e join work_thread t on t.id = e.thread_id
		where e.org_id = $1 and (t.id = $2 or t.origin_bot_id = $3) and t.created_by_user_id = $4
			and e.payload->>'type' = 'artifact'
		order by e.id desc limit $5`, act.OrgID, b.threadID, b.id, act.UserID, botFilesLimit+1)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var runID string
		var raw *string
		var at time.Time
		if err := rows.Scan(&runID, &raw, &at); err != nil {
			a.fail(w, r, err)
			return
		}
		path, ok := canonicalRunArtifactPath(deref(raw), runID)
		if !ok || seen[path] {
			continue
		}
		seen[path] = true
		info, err := os.Lstat(filepath.Join(roots.Org, filepath.FromSlash(path)))
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		files = append(files, newBotFile(path, "bot", info, at))
	}
	if err := rows.Err(); err != nil {
		a.fail(w, r, err)
		return
	}
	if b.threadID != nil {
		entries, _ := os.ReadDir(filepath.Join(roots.Uploads, *b.threadID))
		for _, e := range entries {
			info, err := e.Info()
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			files = append(files, newBotFile("uploads/"+*b.threadID+"/"+e.Name(), "you", info, info.ModTime()))
		}
	}
	sort.SliceStable(files, func(i, j int) bool { return files[i].At > files[j].At })
	more := len(files) > botFilesLimit
	if more {
		files = files[:botFilesLimit]
	}
	sendJSON(w, http.StatusOK, map[string]any{"files": files, "more": more})
}

// readUpload reads a file that a person attached in a thread.
func readUpload(orgID, threadID, name string) ([]byte, error) {
	roots, err := orgWorkspace(orgID)
	if err != nil {
		return nil, err
	}
	if !isUUID(threadID) || name == "" || name != filepath.Base(name) || name == "." || name == ".." {
		return nil, os.ErrNotExist
	}
	file := filepath.Join(roots.Uploads, threadID, name)
	info, err := os.Lstat(file)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, os.ErrNotExist
	}
	return os.ReadFile(file)
}
