package webfront

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// A bot keeps notes about its person. Each turn gets the newest notes up to
// a character limit, plus the older notes that match the message.

const (
	botMaxNotes        = 300
	botNoteMaxChars    = 1000
	botNotePromptChars = 6000
	botNoteHits        = 5
	botChatHits        = 8
)

type botNote struct {
	ID        string `json:"id"`
	Text      string `json:"text"`
	UpdatedAt string `json:"updatedAt"`
}

const botWordQuery = `nullif(replace(plainto_tsquery('english', $2)::text, ' & ', ' | '), '')::tsquery`

func scanBotNotes(rows pgx.Rows, err error) ([]botNote, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (botNote, error) {
		var n botNote
		var at time.Time
		err := row.Scan(&n.ID, &n.Text, &at)
		n.UpdatedAt = jsTime(at)
		return n, err
	})
}

func (a *API) botNotes(ctx context.Context, botID string) ([]botNote, error) {
	return scanBotNotes(a.DB.Query(ctx, `select id::text, text, updated_at from bot_memory where bot_id = $1::uuid
		order by updated_at desc, id limit $2`, botID, botMaxNotes))
}

func (a *API) searchBotNotes(ctx context.Context, botID, query string) ([]botNote, error) {
	return scanBotNotes(a.DB.Query(ctx, `select id::text, text, updated_at from bot_memory
		where bot_id = $1::uuid and to_tsvector('english', text) @@ `+botWordQuery+`
		order by ts_rank_cd(to_tsvector('english', text), `+botWordQuery+`) desc, updated_at desc limit $3`,
		botID, query, botNoteHits))
}

// botPromptNotes are the notes of one turn: the newest notes that fit the
// character limit, then the older notes that match the message.
func (a *API) botPromptNotes(ctx context.Context, botID, message string) ([]botNote, error) {
	all, err := a.botNotes(ctx, botID)
	if err != nil {
		return nil, err
	}
	var out []botNote
	used := 0
	for _, n := range all {
		if used+len(n.Text) > botNotePromptChars {
			break
		}
		used += len(n.Text)
		out = append(out, n)
	}
	if len(out) == len(all) || jsTrim(message) == "" {
		return out, nil
	}
	shown := map[string]bool{}
	for _, n := range out {
		shown[n.ID] = true
	}
	found, err := a.searchBotNotes(ctx, botID, message)
	if err != nil {
		return nil, err
	}
	for _, n := range found {
		if !shown[n.ID] {
			out = append(out, n)
		}
	}
	return out, nil
}

type botChatHit struct {
	At   string `json:"at"`
	From string `json:"from"`
	Text string `json:"text"`
}

// searchBotChat finds earlier messages of one chat by their words.
func (a *API) searchBotChat(ctx context.Context, threadID, query string) ([]botChatHit, error) {
	const body = `left(content, 20000)`
	rows, err := a.DB.Query(ctx, `select created_at, role,
			ts_headline('english', `+body+`, `+botWordQuery+`, 'StartSel="", StopSel="", MaxWords=90, MinWords=40')
		from work_message
		where thread_id = $1::uuid and role in ('user', 'assistant') and to_tsvector('english', `+body+`) @@ `+botWordQuery+`
		order by ts_rank_cd(to_tsvector('english', `+body+`), `+botWordQuery+`) desc, created_at desc limit $3`,
		threadID, query, botChatHits)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (botChatHit, error) {
		var h botChatHit
		var at time.Time
		var role string
		err := row.Scan(&at, &role, &h.Text)
		h.At, h.From = jsTime(at), pick(role == "user", "person", "bot")
		return h, err
	})
}

func (a *API) botMemoryTools(in agentCoreInput) []toolDef {
	botID, orgID := in.Bot.BotID, in.OrgID
	const result = " The result's content[0] is JSON text; read it with JSON.parse."
	noteText := func(args *jsObj) (string, error) {
		text := jsTrim(stringArg(args, "text"))
		if text == "" {
			return "", doorRefusal("text must say the fact")
		}
		return text, nil
	}
	return []toolDef{
		{server: "neko_bot", name: "save_memory",
			description: "Save one fact as a note that you keep across days." + result,
			props:       []toolProp{strProp("text", 1, botNoteMaxChars, true)},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				text, err := noteText(args)
				if err != nil {
					return botJSON(nil, err)
				}
				var id string
				err = a.DB.QueryRow(ctx, `select id::text from bot_memory where bot_id = $1::uuid and lower(text) = lower($2) limit 1`,
					botID, text).Scan(&id)
				if err == nil {
					return botJSON(map[string]any{"memory_id": id}, nil)
				}
				if !errors.Is(err, pgx.ErrNoRows) {
					return toolResult{}, err
				}
				var count int
				if err := a.DB.QueryRow(ctx, `select count(*) from bot_memory where bot_id = $1::uuid`, botID).Scan(&count); err != nil {
					return toolResult{}, err
				}
				if count >= botMaxNotes {
					return botJSON(nil, doorRefusal("you hold the most notes that a bot can hold; forget one first"))
				}
				err = a.DB.QueryRow(ctx, `insert into bot_memory (org_id, bot_id, text) values ($1, $2::uuid, $3) returning id::text`,
					orgID, botID, text).Scan(&id)
				return botJSON(map[string]any{"memory_id": id}, err)
			}},
		{server: "neko_bot", name: "update_memory",
			description: "Replace the text of one of your notes, by its memory_id." + result,
			props:       []toolProp{strProp("memory_id", 1, 64, true), strProp("text", 1, botNoteMaxChars, true)},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				text, err := noteText(args)
				if err != nil {
					return botJSON(nil, err)
				}
				id := jsTrim(stringArg(args, "memory_id"))
				if !isUUID(id) {
					return botJSON(nil, doorRefusal("no such note"))
				}
				tag, err := a.DB.Exec(ctx, `update bot_memory set text = $3, updated_at = now() where bot_id = $1::uuid and id = $2::uuid`, botID, id, text)
				if err == nil && tag.RowsAffected() == 0 {
					err = doorRefusal("no such note")
				}
				return botJSON(map[string]any{"memory_id": id}, err)
			}},
		{server: "neko_bot", name: "forget_memory",
			description: "Delete one of your notes, by its memory_id." + result,
			props:       []toolProp{strProp("memory_id", 1, 64, true)},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				id := jsTrim(stringArg(args, "memory_id"))
				if !isUUID(id) {
					return botJSON(nil, doorRefusal("no such note"))
				}
				tag, err := a.DB.Exec(ctx, `delete from bot_memory where bot_id = $1::uuid and id = $2::uuid`, botID, id)
				if err == nil && tag.RowsAffected() == 0 {
					err = doorRefusal("no such note")
				}
				return botJSON(map[string]any{"forgotten": true}, err)
			}},
		{server: "neko_bot", name: "search_memory",
			description: "Find your notes by their words." + result,
			props:       []toolProp{strProp("query", 1, 300, true)},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				found, err := a.searchBotNotes(ctx, botID, jsTrim(stringArg(args, "query")))
				if found == nil {
					found = []botNote{}
				}
				return botJSON(map[string]any{"notes": found}, err)
			}},
		{server: "neko_bot", name: "search_chat",
			description: "Find earlier messages of this chat by their words." + result,
			props:       []toolProp{strProp("query", 1, 300, true)},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				found, err := a.searchBotChat(ctx, in.ThreadID, jsTrim(stringArg(args, "query")))
				if found == nil {
					found = []botChatHit{}
				}
				return botJSON(map[string]any{"messages": found}, err)
			}},
	}
}

func botNoteLines(notes []botNote) string {
	lines := make([]string, len(notes))
	for i, n := range notes {
		lines[i] = "- " + n.Text + " (memory_id " + n.ID + ")"
	}
	return strings.Join(lines, "\n")
}

// botMemoryDelete is DELETE /api/v1/bots/{botId}/memories/{memoryId}.
func (a *API) botMemoryDelete(w http.ResponseWriter, r *http.Request) {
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
	id := r.PathValue("memoryId")
	if b == nil || !isUUID(id) {
		sendError(w, http.StatusNotFound, "not found")
		return
	}
	tag, err := a.DB.Exec(ctx, `delete from bot_memory where bot_id = $1::uuid and id = $2::uuid`, b.id, id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if tag.RowsAffected() == 0 {
		sendError(w, http.StatusNotFound, "not found")
		return
	}
	sendJSON(w, http.StatusOK, map[string]any{"ok": true})
}
