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
	botTaskHits        = 5
	botTaskSearchSpan  = 300
	botTaskAnswerChars = 600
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
	Chat string `json:"chat"`
	From string `json:"from"`
	Text string `json:"text"`
}

// searchBotChats finds earlier messages by their words: in one chat, in the
// chats of the bots of the bot's person, and in that person's group chats.
func (a *API) searchBotChats(ctx context.Context, botID, threadID, query string) ([]botChatHit, error) {
	const body = `left(m.content || coalesce((select string_agg(E'\n\n[Card shown]\n' || concat_ws(E'\n', c.card->>'title', c.card->>'table', c.card->>'callout'), '' order by e.id, c.n)
		from work_run_event e, lateral (select s::jsonb as card, n from jsonb_array_elements_text(
			case when jsonb_typeof(e.payload->'source') = 'array' then e.payload->'source' else '[]' end) with ordinality x(s, n)) c
		where m.role = 'assistant' and e.run_id = m.run_id and e.kind = 'surface'), ''), 20000)`
	rows, err := a.DB.Query(ctx, `select m.created_at, m.role, coalesce(author.name, own.name, ''), coalesce(own.name, t.title, ''),
			ts_headline('english', `+body+`, `+botWordQuery+`, 'StartSel="", StopSel="", MaxWords=90, MinWords=40')
		from work_message m
		join work_thread t on t.id = m.thread_id
		join bot me on me.id = $1::uuid
		left join bot own on own.thread_id = t.id
		left join bot author on author.id = m.author_bot_id
		where m.role in ('user', 'assistant') and to_tsvector('english', `+body+`) @@ `+botWordQuery+`
			and (t.id = $4::uuid or (t.org_id = me.org_id and (own.owner_user_id = me.owner_user_id
				or (t.channel = 'group' and t.created_by_user_id = me.owner_user_id))))
		order by ts_rank_cd(to_tsvector('english', `+body+`), `+botWordQuery+`) desc, m.created_at desc limit $3`,
		botID, query, botChatHits, threadID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (botChatHit, error) {
		var h botChatHit
		var at time.Time
		var role, bot string
		err := row.Scan(&at, &role, &bot, &h.Chat, &h.Text)
		h.At, h.From = jsTime(at), pick(role == "user", "person", orDefault(bot, "bot"))
		return h, err
	})
}

type botTaskHit struct {
	TaskID string `json:"task_id"`
	Bot    string `json:"bot"`
	At     string `json:"at"`
	Title  string `json:"title"`
	Answer string `json:"answer"`
}

// searchBotTasks finds earlier tasks of the bots of the bot's person by the
// words of the request, the answer and the cards.
func (a *API) searchBotTasks(ctx context.Context, botID, query string) ([]botTaskHit, error) {
	rows, err := a.DB.Query(ctx, `with recent as (
			select t.id, t.title, t.created_at, b.name
			from bot me
			join bot b on b.org_id = me.org_id and b.owner_user_id = me.owner_user_id
			join work_thread t on t.origin_bot_id = b.id and t.org_id = me.org_id and t.channel = $4
				and t.created_by_user_id = me.owner_user_id and t.pack_service_key_id is null
			where me.id = $1::uuid
			order by t.created_at desc, t.id desc limit $5
		), task as (
			select r.*,
				coalesce((select string_agg(left(m.content, 20000), E'\n\n' order by m.created_at, m.id)
					from work_message m where m.thread_id = r.id and m.role = 'assistant'), '') as answer,
				coalesce((select string_agg(left(m.content, 20000), E'\n\n' order by m.created_at, m.id)
					from work_message m where m.thread_id = r.id and m.role = 'user'), '') as asked
			from recent r
		), ranked as (
			select k.*, to_tsvector('english', coalesce(k.title, '') || ' ' || k.asked || ' ' || k.answer) as words from task k
		)
		select id::text, name, created_at, coalesce(title, ''), left(answer, $6)
		from ranked
		where words @@ `+botWordQuery+` or exists (select 1 from work_run r join work_run_event e on e.run_id = r.id
			where r.thread_id = ranked.id and e.kind = 'surface' and jsonb_to_tsvector('english', e.payload, '["string"]') @@ `+botWordQuery+`)
		order by ts_rank_cd(words, `+botWordQuery+`) desc, created_at desc, id desc limit $3`,
		botID, query, botTaskHits, doorChannel, botTaskSearchSpan, botTaskAnswerChars)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (botTaskHit, error) {
		var h botTaskHit
		var at time.Time
		err := row.Scan(&h.TaskID, &h.Bot, &at, &h.Title, &h.Answer)
		h.At = jsTime(at)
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
			description: "Find earlier messages and earlier tasks by their words, in all chats of your person's bots." + result,
			props:       []toolProp{strProp("query", 1, 300, true)},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				query := jsTrim(stringArg(args, "query"))
				messages, err := a.searchBotChats(ctx, botID, in.ThreadID, query)
				if err != nil {
					return toolResult{}, err
				}
				tasks, err := a.searchBotTasks(ctx, botID, query)
				if messages == nil {
					messages = []botChatHit{}
				}
				if tasks == nil {
					tasks = []botTaskHit{}
				}
				return botJSON(map[string]any{"messages": messages, "tasks": tasks}, err)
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
