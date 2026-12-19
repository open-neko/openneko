package webfront

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// A person can reply to a message of a chat and react to a bot message
// with one emoji. A reaction wakes no bot: the bot reads it with the next
// message of the person.

var reactionEmojis = []string{"👍", "👎", "❤️", "😂", "🎉"}

const (
	replyExcerptMax  = 200
	replyPromptMax   = 600
	reactionQuoteMax = 160
)

type replyQuote struct {
	ID      string `json:"id"`
	Role    string `json:"role"`
	Author  string `json:"author"`
	Excerpt string `json:"excerpt"`
}

var fencedBlock = regexp.MustCompile("(?s)```.*?(```|$)")

// messageExcerpt is the text of a message on one line, cut to max runes.
func messageExcerpt(content string, max int) string {
	body, _ := splitWorkMentions(content)
	if text := fencedBlock.ReplaceAllString(body, " "); strings.TrimSpace(text) != "" {
		body = text
	}
	line := strings.Join(strings.Fields(strings.NewReplacer("*", "", "#", "", "`", "", "|", " ", "_", " ").Replace(body)), " ")
	if r := []rune(line); len(r) > max {
		line = strings.TrimSpace(string(r[:max])) + "…"
	}
	return line
}

// replyField reads the optional replyTo of a request body. ok is false when
// replyTo is no message id or names a message of another thread. A replyTo
// that names no message gives no quote: an edit can remove the quoted
// message before a queued message goes out.
func (a *API) replyField(ctx context.Context, body any, orgID, threadID string) (replyTo string, ok bool, err error) {
	replyTo, _ = fieldString(body, "replyTo")
	if replyTo == "" {
		return "", true, nil
	}
	if !isUUID(replyTo) || !isUUID(threadID) {
		return "", false, nil
	}
	var here bool
	err = a.DB.QueryRow(ctx, `select thread_id = $3::uuid from work_message where org_id = $1 and id = $2::uuid`,
		orgID, replyTo, threadID).Scan(&here)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", true, nil
	}
	if err != nil || !here {
		return "", false, err
	}
	return replyTo, true, nil
}

func setReplyTo(ctx context.Context, db execer, runID, replyTo string) error {
	if replyTo == "" {
		return nil
	}
	_, err := db.Exec(ctx, `update work_message set reply_to_id = $2::uuid where run_id = $1::uuid and role = 'user' and reply_to_id is null`,
		runID, replyTo)
	return err
}

// messageReaction is PUT and DELETE /api/v1/work/threads/{threadId}/messages/{messageId}/reaction.
func (a *API) messageReaction(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	act, err := a.currentActor(ctx, r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	threadID, messageID := r.PathValue("threadId"), r.PathValue("messageId")
	owned, err := a.workThreadOwned(ctx, act, threadID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var role string
	if owned && isUUID(messageID) {
		err = noRows(a.DB.QueryRow(ctx, `select role from work_message where org_id = $1 and thread_id = $2::uuid and id = $3::uuid`,
			act.OrgID, threadID, messageID).Scan(&role))
		if err != nil {
			a.fail(w, r, err)
			return
		}
	}
	if role == "" {
		sendError(w, http.StatusNotFound, "Message not found")
		return
	}
	if role != "assistant" {
		sendError(w, http.StatusBadRequest, "You can react to a bot message only.")
		return
	}
	if r.Method == http.MethodDelete {
		if _, err := a.DB.Exec(ctx, `delete from work_message_reaction where message_id = $1::uuid and user_id = $2`, messageID, act.UserID); err != nil {
			a.fail(w, r, err)
			return
		}
		sendJSON(w, http.StatusOK, map[string]any{"reaction": nil})
		return
	}
	body, _ := readBody(r)
	emoji, _ := fieldString(body, "emoji")
	if !slices.Contains(reactionEmojis, emoji) {
		sendError(w, http.StatusBadRequest, "emoji must be one of "+strings.Join(reactionEmojis, " "))
		return
	}
	if _, err := a.DB.Exec(ctx, `insert into work_message_reaction (message_id, org_id, user_id, emoji) values ($1::uuid, $2, $3, $4)
		on conflict (message_id, user_id) do update set emoji = excluded.emoji, created_at = now(), seen_at = null
		where work_message_reaction.emoji <> excluded.emoji`, messageID, act.OrgID, act.UserID, emoji); err != nil {
		a.fail(w, r, err)
		return
	}
	sendJSON(w, http.StatusOK, map[string]any{"reaction": emoji})
}

// botReactTools give a bot the reaction in place of a written answer.
func (a *API) botReactTools(in agentCoreInput) []toolDef {
	return []toolDef{{server: "neko_bot", name: "react_message",
		description: "React to the latest message of your person with one emoji: " + strings.Join(reactionEmojis, " ") + ".",
		props:       []toolProp{strProp("emoji", 1, 16, true)},
		call: func(ctx context.Context, args *jsObj) (toolResult, error) {
			emoji := jsTrim(stringArg(args, "emoji"))
			if !slices.Contains(reactionEmojis, emoji) {
				return botJSON(nil, doorRefusal("emoji must be one of "+strings.Join(reactionEmojis, " ")))
			}
			if in.Bot.Wake {
				return botJSON(nil, doorRefusal("your person sent no message in this turn"))
			}
			var messageID string
			err := a.DB.QueryRow(ctx, `select id::text from work_message where org_id = $1 and thread_id = $2::uuid and role = 'user'
				order by run_id::text = $3 desc nulls last, created_at desc limit 1`, in.OrgID, in.ThreadID, in.RunID).Scan(&messageID)
			if errors.Is(err, pgx.ErrNoRows) {
				return botJSON(nil, doorRefusal("your person sent no message in this chat"))
			}
			if err != nil {
				return toolResult{}, err
			}
			if _, err := a.DB.Exec(ctx, `insert into work_message_bot_reaction (message_id, org_id, bot_id, emoji) values ($1::uuid, $2, $3::uuid, $4)
				on conflict (message_id, bot_id) do update set emoji = excluded.emoji, created_at = now()
				where work_message_bot_reaction.emoji <> excluded.emoji`, messageID, in.OrgID, in.Bot.BotID, emoji); err != nil {
				return toolResult{}, err
			}
			in.Bot.reacted.Store(true)
			return botJSON(map[string]any{"reaction": emoji}, nil)
		}}}
}

type botReply struct{ Author, Text string }

type botReaction struct{ Emoji, Text string }

// turnReply is the message that the person's message of the turn replies
// to. A turn that a group message started by @name reads the newest
// message of the person.
func (a *API) turnReply(ctx context.Context, orgID, threadID, runID string, named bool, bot threadBot, person string) (*botReply, error) {
	var role, content, author, pack *string
	err := a.DB.QueryRow(ctx, `select q.role, q.content, b.name, q.author_pack_id from work_message m
		left join work_message q on q.id = m.reply_to_id
		left join bot b on b.id = q.author_bot_id
		where m.org_id = $1 and m.thread_id = $2::uuid and m.role = 'user' and (m.run_id::text = $3 or $4)
		order by m.created_at desc limit 1`, orgID, threadID, runID, named).Scan(&role, &content, &author, &pack)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && role == nil {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	text := messageExcerpt(*content, replyPromptMax)
	switch *role {
	case "user":
		return &botReply{Author: person, Text: text}, nil
	case "service":
		label := a.packServiceLabel(ctx, orgID, deref(pack))
		return &botReply{Author: label, Text: packServiceQuote(label, text)}, nil
	}
	return &botReply{Author: orDefault(deref(author), bot.Name), Text: text}, nil
}

// packServiceLabel is the name that the chat shows for the service of a pack.
func (a *API) packServiceLabel(ctx context.Context, orgID, packID string) string {
	if packID == "" {
		return "outside"
	}
	_, label, _ := a.packService(ctx, orgID, packID)
	return label
}

// takeReactions gives the person's reactions to the bot's messages that
// the bot has not read, and marks them read.
func (a *API) takeReactions(ctx context.Context, threadID, botID string, group bool) ([]botReaction, error) {
	rows, err := a.DB.Query(ctx, `update work_message_reaction r set seen_at = now() from work_message m
		where m.id = r.message_id and m.thread_id = $1::uuid and m.role = 'assistant' and r.seen_at is null
			and (m.author_bot_id = $2::uuid or (m.author_bot_id is null and not $3))
		returning r.emoji, m.content, r.created_at`, threadID, botID, group)
	if err != nil {
		return nil, err
	}
	type seen struct {
		botReaction
		at time.Time
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (seen, error) {
		var s seen
		err := row.Scan(&s.Emoji, &s.Text, &s.at)
		s.Text = messageExcerpt(s.Text, reactionQuoteMax)
		return s, err
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(list, func(x, y seen) int { return x.at.Compare(y.at) })
	out := make([]botReaction, len(list))
	for i, s := range list {
		out[i] = s.botReaction
	}
	return out, nil
}

func botFeedbackSections(in botPromptInput) string {
	var parts []string
	if in.Reply != nil {
		parts = append(parts, section("bot_reply", "person", orDefault(in.Person, "the operator"), "author", in.Reply.Author, "quote", in.Reply.Text))
	}
	if len(in.Reactions) > 0 {
		lines := make([]string, len(in.Reactions))
		for i, r := range in.Reactions {
			lines[i] = "- " + r.Emoji + " on: \"" + r.Text + "\""
		}
		parts = append(parts, section("bot_reactions", "person", orDefault(in.Person, "the operator"), "lines", strings.Join(lines, "\n")))
		if slices.ContainsFunc(in.Reactions, func(r botReaction) bool { return r.Emoji == "👎" }) {
			parts = append(parts, section("bot_thumbs_down", "person", orDefault(in.Person, "the operator")))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "\n\n" + strings.Join(parts, "\n\n")
}
