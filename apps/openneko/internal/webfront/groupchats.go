package webfront

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"

	"github.com/open-neko/neko/apps/openneko/internal/jobs"
)

// A group chat is a thread of one person with several of their bots. A
// message reaches a bot when it names the bot with @name. A message with no
// @name wakes no bot.

const (
	groupNameMax    = 60
	groupMinMembers = 2
	groupMaxMembers = 8
	groupMessageMax = 8000
)

type chatBot struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Coat    string `json:"coat"`
	Pattern string `json:"pattern"`
}

type groupChat struct {
	ThreadID      string    `json:"threadId"`
	Name          string    `json:"name"`
	Members       []chatBot `json:"members"`
	LastMessageAt string    `json:"lastMessageAt"`
	Preview       string    `json:"preview"`
	Running       bool      `json:"running"`
}

// chatMembers lists the bots of a group chat. A thread that is no group
// chat has none.
func (a *API) chatMembers(ctx context.Context, threadID string) ([]chatBot, error) {
	if !isUUID(threadID) {
		return nil, nil
	}
	rows, err := a.DB.Query(ctx, `select b.id::text, b.name, b.coat, b.pattern from chat_member m
		join work_thread t on t.id = m.thread_id and t.channel = 'group'
		join bot b on b.id = m.bot_id where m.thread_id = $1::uuid order by m.added_at, b.name`, threadID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[chatBot])
}

// namedBots finds the members that a message names with @name, in the order
// of their first mention. Each member is in the result once.
func namedBots(text string, members []chatBot) []chatBot {
	lower := []rune(strings.ToLower(text))
	type hit struct {
		at     int
		member chatBot
	}
	var hits []hit
	for _, m := range members {
		name := []rune("@" + strings.ToLower(m.Name))
		for i := 0; i+len(name) <= len(lower); i++ {
			if !slices.Equal(lower[i:i+len(name)], name) {
				continue
			}
			end := i + len(name)
			if end < len(lower) && (unicode.IsLetter(lower[end]) || unicode.IsDigit(lower[end])) {
				continue
			}
			hits = append(hits, hit{i, m})
			break
		}
	}
	// A longer name wins the place that a shorter name shares with it.
	slices.SortStableFunc(hits, func(x, y hit) int {
		if x.at != y.at {
			return x.at - y.at
		}
		return len(y.member.Name) - len(x.member.Name)
	})
	out := make([]chatBot, 0, len(hits))
	for i, h := range hits {
		if i > 0 && hits[i-1].at == h.at {
			continue
		}
		out = append(out, h.member)
	}
	return out
}

// runBotFor is the bot that speaks in a run: the bot that a group chat run
// names, or the bot whose chat the thread is.
func (a *API) runBotFor(ctx context.Context, orgID, threadID, runID string) (*threadBot, error) {
	var b threadBot
	err := a.DB.QueryRow(ctx, `select b.id::text, b.name, b.instructions from work_run r join bot b on b.id = r.bot_id
		where r.org_id = $1 and r.id::text = $2`, orgID, runID).Scan(&b.ID, &b.Name, &b.Instructions)
	if errors.Is(err, pgx.ErrNoRows) {
		return a.threadBotFor(ctx, orgID, threadID)
	}
	return &b, err
}

// groupAuthors gives the bot name of each message of a group chat that a
// bot wrote.
func (a *API) groupAuthors(ctx context.Context, threadID string) (map[string]string, error) {
	rows, err := a.DB.Query(ctx, `select m.id::text, b.name from work_message m join bot b on b.id = m.author_bot_id
		where m.thread_id = $1::uuid`, threadID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = name
	}
	return out, rows.Err()
}

// wakeNamedBots puts the message in the inbox of each member that it names,
// except the bot that wrote it, and queues one wake for each.
func (a *API) wakeNamedBots(ctx context.Context, orgID, threadID, messageID, authorBotID string, named []chatBot) error {
	if a.Jobs == nil || messageID == "" {
		return nil
	}
	return pgx.BeginFunc(ctx, a.DB, func(tx pgx.Tx) error {
		for _, m := range named {
			if m.ID == authorBotID {
				continue
			}
			// Only a message of a group chat that holds the bot, of the person who owns the bot, goes in.
			tag, err := tx.Exec(ctx, `insert into bot_inbox (org_id, bot_id, message_id)
				select w.org_id, b.id, w.id from work_message w
				join work_thread t on t.id = w.thread_id and t.channel = 'group'
				join chat_member c on c.thread_id = t.id and c.bot_id = $2::uuid
				join bot b on b.id = c.bot_id and b.org_id = w.org_id and b.owner_user_id = t.created_by_user_id
				where w.org_id = $1 and w.id = $3::uuid and w.thread_id = $4::uuid on conflict do nothing`, orgID, m.ID, messageID, threadID)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				continue
			}
			if err := a.Jobs.BotWake(ctx, tx, jobs.BotWakeArgs{OrgID: orgID, BotID: m.ID, GroupThreadID: threadID, MessageID: messageID}); err != nil {
				return err
			}
		}
		return nil
	})
}

// afterGroupAnswer wakes the bots that the answer of a group chat run names.
func (a *API) afterGroupAnswer(ctx context.Context, orgID, threadID, runID, botID, text string, members []chatBot) error {
	named := namedBots(text, members)
	if len(named) == 0 {
		return nil
	}
	var messageID string
	if err := noRows(a.DB.QueryRow(ctx, `select id::text from work_message where run_id = $1::uuid and role = 'assistant'
		order by created_at desc limit 1`, runID).Scan(&messageID)); err != nil {
		return err
	}
	return a.wakeNamedBots(ctx, orgID, threadID, messageID, botID, named)
}

func (a *API) groupChatList(ctx context.Context, act actor, threadID string) ([]groupChat, error) {
	rows, err := a.DB.Query(ctx, `select t.id::text, t.title, t.last_message_at,
			coalesce((select content from work_message where thread_id = t.id order by created_at desc, id desc limit 1), ''),
			exists (select 1 from work_run where thread_id = t.id and status in ('queued', 'running'))
		from work_thread t where t.org_id = $1 and t.channel = 'group' and t.created_by_user_id = $2
			and ($3 = '' or t.id::text = $3)
		order by t.last_message_at desc, t.created_at desc`, act.OrgID, act.UserID, threadID)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (groupChat, error) {
		var g groupChat
		var last time.Time
		var preview string
		err := row.Scan(&g.ThreadID, &g.Name, &last, &preview, &g.Running)
		g.LastMessageAt, g.Preview = jsTime(last), botPreview(preview)
		return g, err
	})
	if err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Members, err = a.chatMembers(ctx, out[i].ThreadID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// groups is GET /api/v1/group-chats.
func (a *API) groupChats(w http.ResponseWriter, r *http.Request) {
	act, ok := a.botActor(w, r)
	if !ok {
		return
	}
	list, err := a.groupChatList(r.Context(), act, "")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	sendJSON(w, http.StatusOK, map[string]any{"groups": list})
}

// groupChatCreate is POST /api/v1/group-chats.
func (a *API) groupChatCreate(w http.ResponseWriter, r *http.Request) {
	act, ok := a.botActor(w, r)
	if !ok {
		return
	}
	body, _ := readBody(r)
	name, _ := fieldString(body, "name")
	name = jsSlice(strings.TrimFunc(name, isJSSpace), groupNameMax)
	raw, _ := field(body, "botIds")
	list, _ := raw.([]any)
	var ids []string
	for _, v := range list {
		if s, ok := v.(string); ok && isUUID(s) && !slices.Contains(ids, s) {
			ids = append(ids, s)
		}
	}
	if name == "" || len(ids) < groupMinMembers || len(ids) > groupMaxMembers {
		sendError(w, http.StatusBadRequest, "Give the group a name and two to eight of your bots.")
		return
	}
	ctx := r.Context()
	var threadID string
	err := pgx.BeginFunc(ctx, a.DB, func(tx pgx.Tx) error {
		var owned int
		if err := tx.QueryRow(ctx, `select count(*) from bot where org_id = $1 and owner_user_id = $2 and id::text = any($3)`,
			act.OrgID, act.UserID, ids).Scan(&owned); err != nil {
			return err
		}
		if owned != len(ids) {
			return errNoSuchBot
		}
		if err := tx.QueryRow(ctx, `insert into work_thread (org_id, title, channel, created_by_user_id, backend_state)
			values ($1, $2, 'group', $3, '{}') returning id::text`, act.OrgID, name, act.UserID).Scan(&threadID); err != nil {
			return err
		}
		for i, id := range ids {
			if _, err := tx.Exec(ctx, `insert into chat_member (thread_id, bot_id, added_at) values ($1::uuid, $2::uuid, now() + $3 * interval '1 millisecond')`,
				threadID, id, i); err != nil {
				return err
			}
		}
		return nil
	})
	if errors.Is(err, errNoSuchBot) {
		sendError(w, http.StatusBadRequest, "A group holds only your own bots.")
		return
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	made, err := a.groupChatList(ctx, act, threadID)
	if err != nil || len(made) != 1 {
		a.fail(w, r, errors.Join(err, errors.New("the new group did not load")))
		return
	}
	sendJSON(w, http.StatusCreated, map[string]any{"group": made[0]})
}

var errNoSuchBot = errors.New("no such bot")

// groupChatDetail is GET /api/v1/group-chats/{threadId}. A thread that is no group
// chat of the person answers with group null.
func (a *API) groupChatDetail(w http.ResponseWriter, r *http.Request) {
	act, ok := a.botActor(w, r)
	if !ok {
		return
	}
	threadID := r.PathValue("threadId")
	if !isUUID(threadID) {
		sendJSON(w, http.StatusOK, map[string]any{"group": nil})
		return
	}
	found, err := a.groupChatList(r.Context(), act, threadID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if len(found) == 0 {
		sendJSON(w, http.StatusOK, map[string]any{"group": nil})
		return
	}
	sendJSON(w, http.StatusOK, map[string]any{"group": found[0]})
}

// groupChatDelete is DELETE /api/v1/group-chats/{threadId}: it deletes the chat. The
// bots stay.
func (a *API) groupChatDelete(w http.ResponseWriter, r *http.Request) {
	act, ok := a.botActor(w, r)
	if !ok {
		return
	}
	threadID := r.PathValue("threadId")
	if !isUUID(threadID) {
		sendError(w, http.StatusNotFound, "not found")
		return
	}
	ctx := r.Context()
	var live bool
	if err := a.DB.QueryRow(ctx, `select exists (select 1 from work_run where thread_id = $1::uuid and status in ('queued', 'running'))`,
		threadID).Scan(&live); err != nil {
		a.fail(w, r, err)
		return
	}
	if live {
		sendError(w, http.StatusConflict, "A bot is at work in this group. Wait for its answer.")
		return
	}
	tag, err := a.DB.Exec(ctx, `delete from work_thread where org_id = $1 and id = $2::uuid and channel = 'group' and created_by_user_id = $3`,
		act.OrgID, threadID, act.UserID)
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

// groupChatMessage is POST /api/v1/group-chats/{threadId}/messages: a message of the
// person that names no bot. It wakes no bot.
func (a *API) groupChatMessage(w http.ResponseWriter, r *http.Request) {
	act, ok := a.botActor(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	threadID := r.PathValue("threadId")
	found, err := a.groupChatList(ctx, act, pick(isUUID(threadID), threadID, "-"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if len(found) == 0 {
		sendError(w, http.StatusNotFound, "not found")
		return
	}
	body, _ := readBody(r)
	raw, _ := fieldString(body, "message")
	message := jsSlice(jsTrim(raw), groupMessageMax)
	if message == "" {
		sendError(w, http.StatusBadRequest, "message is required")
		return
	}
	if len(namedBots(message, found[0].Members)) > 0 {
		sendError(w, http.StatusConflict, "This message names a bot. Send it as a question.")
		return
	}
	replyTo, ok, err := a.replyField(ctx, body, act.OrgID, threadID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if !ok {
		sendError(w, http.StatusBadRequest, "replyTo must name a message of this chat")
		return
	}
	if _, err := a.DB.Exec(ctx, `insert into work_message (org_id, thread_id, run_id, role, content, reply_to_id)
		values ($1, $2::uuid, null, 'user', $3, $4::uuid)`, act.OrgID, threadID, message, nullable(replyTo)); err != nil {
		a.fail(w, r, err)
		return
	}
	if _, err := a.DB.Exec(ctx, `update work_thread set updated_at = now(), last_message_at = now() where id = $1::uuid`, threadID); err != nil {
		a.fail(w, r, err)
		return
	}
	sendJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// startGroupRun gives the run of a person's message to the first bot that
// the message names, and wakes each other bot that it names.
func (a *API) startGroupRun(ctx context.Context, orgID, threadID, runID string, named []chatBot, wake bool) error {
	if _, err := a.DB.Exec(ctx, `update work_run set bot_id = $2::uuid where id = $1::uuid and bot_id is null`, runID, named[0].ID); err != nil {
		return err
	}
	if !wake || len(named) == 1 {
		return nil
	}
	var messageID string
	if err := noRows(a.DB.QueryRow(ctx, `select id::text from work_message where run_id = $1::uuid and role = 'user'
		order by created_at limit 1`, runID).Scan(&messageID)); err != nil {
		return err
	}
	return a.wakeNamedBots(ctx, orgID, threadID, messageID, named[0].ID, named[1:])
}
