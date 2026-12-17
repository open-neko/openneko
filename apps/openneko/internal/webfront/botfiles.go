package webfront

import (
	"context"
	"errors"
	"io"
	"log"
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
	made, err := a.botComputerFiles(ctx, act, b.id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	files = append(files, made...)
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

const computerFileMaxBytes = 32 << 20

// recordBotFile notes that a bot made a file in the workspace folder of
// its person.
func (a *API) recordBotFile(ctx context.Context, orgID, botID, path, source string, changed time.Time) error {
	_, err := a.DB.Exec(ctx, `insert into bot_file (bot_id, org_id, path, source, changed_at) values ($1, $2, $3, $4, $5)
		on conflict (bot_id, path) do update set source = excluded.source, changed_at = excluded.changed_at`,
		botID, orgID, path, source, changed)
	return err
}

type computerFileInfo struct {
	Path    string `json:"path"`
	Bytes   int64  `json:"bytes"`
	Changed string `json:"changed"`
}

func (a *API) computerFiles(ctx context.Context, id string) (map[string]computerFileInfo, error) {
	var out struct {
		Files []computerFileInfo `json:"files"`
	}
	if err := a.computerJSON(ctx, http.MethodGet, id, "/files", nil, &out); err != nil {
		return nil, err
	}
	byPath := make(map[string]computerFileInfo, len(out.Files))
	for _, f := range out.Files {
		byPath[f.Path] = f
	}
	return byPath, nil
}

// recordBotDownloads gives a bot each file that the browser saved in the
// downloads folder while the turn of the bot ran.
func (a *API) recordBotDownloads(ctx context.Context, orgID string, bot *botCoreInput, started time.Time) {
	userID := bot.Actor.UserID
	if userID == "" || !a.computerOn() {
		return
	}
	files, err := a.computerFiles(ctx, computerID(orgID, userID))
	if err != nil {
		log.Printf("[bot-files] downloads of bot %s not read: %v", bot.BotID, err)
		return
	}
	since := started.Truncate(time.Second).Add(-time.Second)
	for path, f := range files {
		changed, err := time.Parse(time.RFC3339, f.Changed)
		if err != nil || !strings.HasPrefix(path, "downloads/") || changed.Before(since) {
			continue
		}
		if err := a.recordBotFile(ctx, orgID, bot.BotID, path, "downloaded", changed); err != nil {
			log.Printf("[bot-files] download %s of bot %s not recorded: %v", path, bot.BotID, err)
		}
	}
}

func computerFileHref(botID, path string) string {
	segments := strings.Split(path, "/")
	for i, s := range segments {
		segments[i] = url.PathEscape(s)
	}
	return "/api/v1/bots/" + botID + "/computer-files/" + strings.Join(segments, "/")
}

// botComputerFiles gives the files that the bot made on the computer and
// that are still there. A computer that does not answer gives none.
func (a *API) botComputerFiles(ctx context.Context, act actor, botID string) ([]botFile, error) {
	if !a.computerOn() {
		return nil, nil
	}
	rows, err := a.DB.Query(ctx, `select path, source from bot_file where bot_id = $1 order by changed_at desc limit $2`, botID, botFilesLimit+1)
	if err != nil {
		return nil, err
	}
	type made struct{ path, source string }
	var list []made
	for rows.Next() {
		var m made
		if err := rows.Scan(&m.path, &m.source); err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(list) == 0 {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	there, err := a.computerFiles(ctx, computerID(act.OrgID, act.UserID))
	if err != nil {
		log.Printf("[bot-files] files of bot %s not read from the computer: %v", botID, err)
		return nil, nil
	}
	out := []botFile{}
	for _, m := range list {
		f, ok := there[m.path]
		changed, err := time.Parse(time.RFC3339, f.Changed)
		if !ok || err != nil {
			continue
		}
		kind := "file"
		if mediaExt[strings.ToLower(filepath.Ext(m.path))] {
			kind = "media"
		}
		out = append(out, botFile{Name: filepath.Base(m.path), Href: computerFileHref(botID, m.path), Kind: kind, From: "bot",
			SizeBytes: f.Bytes, At: jsTime(changed)})
	}
	return out, nil
}

// botComputerFile is GET /api/v1/bots/{botId}/computer-files/{path...}: a
// file that the bot made on the computer of its person.
func (a *API) botComputerFile(w http.ResponseWriter, r *http.Request) {
	notFound := func() { sendError(w, http.StatusNotFound, "not found") }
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
	path := r.PathValue("path")
	if b == nil || !a.computerOn() || path == "" || badRelPath(path) {
		notFound()
		return
	}
	var known bool
	if err := a.DB.QueryRow(ctx, `select exists (select 1 from bot_file where bot_id = $1 and path = $2)`, b.id, path).Scan(&known); err != nil {
		a.fail(w, r, err)
		return
	}
	if !known {
		notFound()
		return
	}
	segments := strings.Split(path, "/")
	for i, s := range segments {
		segments[i] = url.PathEscape(s)
	}
	res, err := a.computerCall(ctx, http.MethodGet, computerID(act.OrgID, act.UserID), "/files/"+strings.Join(segments, "/"), nil)
	var refusal doorRefusal
	if errors.As(err, &refusal) {
		notFound()
		return
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, computerFileMaxBytes+1))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if len(data) > computerFileMaxBytes {
		sendError(w, http.StatusRequestEntityTooLarge, "The file is over 32 MB.")
		return
	}
	sendFile(w, data, filepath.Base(path))
}
