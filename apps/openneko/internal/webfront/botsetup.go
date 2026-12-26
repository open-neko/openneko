package webfront

import (
	"context"
	"errors"
	"log"
	"slices"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/open-neko/neko/apps/openneko/internal/jobs"
)

// setupOpen reports whether the bot is the default bot of an admin in an
// install whose setup talk is not finished.
func (a *API) setupOpen(ctx context.Context, orgID, botID, userID string) (bool, error) {
	var open bool
	err := noRows(a.DB.QueryRow(ctx, `select o.onboarding_done_at is null and o.setup_complete_at is not null and b.is_default
		from bot b join organization o on o.id = b.org_id where b.org_id = $1 and b.id = $2::uuid and b.owner_user_id = $3`,
		orgID, botID, userID).Scan(&open))
	if err != nil || !open {
		return false, err
	}
	role, err := a.role(ctx, orgID, userID)
	return role == "admin", err
}

// startSetupTalk makes the default bot of the admin write the first message
// of the setup talk. It does nothing when the setup talk is finished.
func (a *API) startSetupTalk(ctx context.Context, act actor) error {
	var done bool
	if err := a.DB.QueryRow(ctx, `select onboarding_done_at is not null from organization where id = $1`, act.OrgID).Scan(&done); err != nil || done {
		return err
	}
	if _, err := a.listBots(ctx, act); err != nil {
		return err
	}
	var botID string
	err := a.DB.QueryRow(ctx, `select id::text from bot where org_id = $1 and owner_user_id = $2 and is_default order by created_at limit 1`,
		act.OrgID, act.UserID).Scan(&botID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	wake := jobs.BotWakeArgs{OrgID: act.OrgID, BotID: botID, Setup: true}
	if a.Jobs != nil {
		return pgx.BeginFunc(ctx, a.DB, func(tx pgx.Tx) error { return a.Jobs.BotWake(ctx, tx, wake) })
	}
	go func() {
		if err := a.BotWake(context.WithoutCancel(ctx), wake); err != nil {
			log.Printf("[setup] the setup talk did not start: %v", err)
		}
	}()
	return nil
}

// databaseKinds are the kinds of database that the form of the chat can
// connect, as the Sources screen lists them.
func databaseKinds() []string {
	kinds := make([]string, 0, len(databaseProductNames))
	for kind := range databaseProductNames {
		if kind != "sqlite" {
			kinds = append(kinds, kind)
		}
	}
	sort.Strings(kinds)
	return kinds
}

// botSetupTools are the tools of a bot for the setup of the install. Only
// the bot of an admin can use them.
func (a *API) botSetupTools(in agentCoreInput) []toolDef {
	kinds := databaseKinds()
	admin := func(ctx context.Context) error {
		act, err := a.runEntitlement(ctx, in.OrgID, in.Bot.Actor, "")
		if err == nil && !act.Admin {
			err = doorRefusal("only an admin can do this; tell your person to ask an admin")
		}
		return err
	}
	return []toolDef{
		{server: "neko_bot", name: "finish_setup",
			description: "Mark the setup of this install as done. Call it once, when your person says the setup is done or the guide says so.",
			call: func(ctx context.Context, _ *jsObj) (toolResult, error) {
				if err := admin(ctx); err != nil {
					return botJSON(nil, err)
				}
				var described bool
				if err := a.DB.QueryRow(ctx, `select exists (select 1 from onboarding_wizard where org_id = $1)
					or exists (select 1 from customer_profile where org_id = $1)`, in.OrgID).Scan(&described); err != nil {
					return botJSON(nil, err)
				}
				if !described {
					return botJSON(nil, doorRefusal("the company is not stored yet; call save_company with its name and a description, then call this again"))
				}
				_, err := a.DB.Exec(ctx, `update organization set onboarding_done_at = coalesce(onboarding_done_at, now()), updated_at = now() where id = $1`, in.OrgID)
				return botJSON(map[string]any{"done": err == nil}, err)
			}},
		{server: "neko_bot", name: "save_name",
			description: "Store the name of your person, as they gave it.",
			props:       []toolProp{strProp("name", 1, 200, true)},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				name := jsTrim(stringArg(args, "name"))
				if name == "" {
					return botJSON(nil, doorRefusal("send the name"))
				}
				_, err := a.DB.Exec(ctx, `update app_user set name = $3, updated_at = now() where org_id = $1 and id = $2`, in.OrgID, in.Bot.Actor.UserID, name)
				return botJSON(map[string]any{"saved": err == nil}, err)
			}},
		{server: "neko_bot", name: "save_company",
			description: "Store what the company is: its name, a description in a few sentences, and the month its financial year starts (1 to 12). " +
				"OpenNeko then builds the business profile in the background, from this and from the connected data. Call it once, after the sources are connected.",
			props: []toolProp{strProp("name", 1, 200, true), strProp("description", 1, 4000, true), {name: "fiscal_month", typ: "integer", min: num(1), max: num(12)}},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				if err := admin(ctx); err != nil {
					return botJSON(nil, err)
				}
				name, note := jsTrim(stringArg(args, "name")), jsTrim(stringArg(args, "description"))
				if name == "" || note == "" {
					return botJSON(nil, doorRefusal("send the name and a description of the company"))
				}
				var month *int16
				if m := optionalInt(args, "fiscal_month"); m != nil && *m >= 1 && *m <= 12 {
					v := int16(*m)
					month = &v
				}
				jobID, inflight, err := a.submitCompany(ctx, in.OrgID, name, &note, month, []string{}, []string{})
				if err != nil {
					return botJSON(nil, err)
				}
				if inflight != "" {
					if _, err := a.DB.Exec(ctx, `update onboarding_wizard set fiscal_year_start_month = coalesce($2, fiscal_year_start_month) where org_id = $1`, in.OrgID, month); err != nil {
						return botJSON(nil, err)
					}
					return botJSON(map[string]any{"saved": true, "profile_build": inflight,
						"note": "the profile build already runs in the background; the month is stored; do not call again"}, nil)
				}
				return botJSON(map[string]any{"saved": true, "profile_build": jobID, "note": "the profile builds in the background"}, nil)
			}},
		{server: "neko_bot", name: "create_bot",
			description: "Make a new bot for your person, with a name and a job in one or two sentences. Call it only after your person agrees to the bot.",
			props:       []toolProp{strProp("name", 1, botNameMax, true), strProp("job", 1, 2000, true)},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				act, err := a.runEntitlement(ctx, in.OrgID, in.Bot.Actor, "")
				if err != nil {
					return botJSON(nil, err)
				}
				name, job := jsTrim(stringArg(args, "name")), jsTrim(stringArg(args, "job"))
				if name == "" || job == "" {
					return botJSON(nil, doorRefusal("send a name and a job"))
				}
				coats := []string{"ginger", "lilac", "snow"}
				made, err := a.createBot(ctx, act, name, coats[len(name)%len(coats)], "solid", false)
				if errors.Is(err, errBotExists) {
					return botJSON(nil, doorRefusal("a bot with this name exists; choose another name"))
				}
				if err != nil {
					return botJSON(nil, err)
				}
				if _, err := a.DB.Exec(ctx, `update bot set instructions = $2, updated_at = now() where id = $1::uuid`, made.ID, job); err != nil {
					return botJSON(nil, err)
				}
				return botJSON(map[string]any{"created": true, "name": made.Name}, nil)
			}},
		{server: "neko_bot", name: "connect_source",
			description: "Show your person a form in this chat to connect a database. The password goes from the form to the server and you never see it. " +
				"Your person tells you when the source is connected. kind is one of: " + strings.Join(kinds, ", ") + ". name is a short name for the source.",
			props: []toolProp{strProp("kind", 0, 20, false), strProp("name", 0, 60, false)},
			call: func(ctx context.Context, args *jsObj) (toolResult, error) {
				act, err := a.runEntitlement(ctx, in.OrgID, in.Bot.Actor, "")
				if err != nil {
					return botJSON(nil, err)
				}
				if !act.Admin {
					return botJSON(nil, doorRefusal("only an admin can connect a data source; tell your person to ask an admin"))
				}
				kind := strings.ToLower(jsTrim(stringArg(args, "kind")))
				if kind != "" && !slices.Contains(kinds, kind) {
					return botJSON(nil, doorRefusal("kind is one of: "+strings.Join(kinds, ", ")))
				}
				if in.Emit == nil {
					return botJSON(nil, doorRefusal("this turn has no chat that can show a form"))
				}
				name := jsTrim(stringArg(args, "name"))
				if err := in.Emit(ctx, jsObjOf("type", "source_request", "source_type", kind, "name", name)); err != nil {
					return toolResult{}, err
				}
				return botJSON(map[string]any{"shown": true, "kind": kind, "name": name}, nil)
			}},
	}
}

// reportSourceForm tells a bot what the connection form in its chat did,
// with a note in the inbox of the bot. The text holds the outcome and the
// server's reason; it never holds a secret. Only the form in the chat of a
// bot of the acting person reaches that bot.
func (a *API) reportSourceForm(ctx context.Context, act actor, threadID, text string) {
	if threadID == "" {
		return
	}
	ctx = context.WithoutCancel(ctx)
	err := pgx.BeginFunc(ctx, a.DB, func(tx pgx.Tx) error {
		var botID, inboxID string
		err := tx.QueryRow(ctx, `insert into bot_inbox (org_id, bot_id, note, note_from)
			select b.org_id, b.id, $4, 'the connection form in your chat' from bot b
			where b.org_id = $1 and b.thread_id::text = $2 and b.owner_user_id = $3
			returning bot_id::text, id::text`, act.OrgID, threadID, act.UserID, text).Scan(&botID, &inboxID)
		if err != nil || a.Jobs == nil {
			return err
		}
		return a.Jobs.BotWake(ctx, tx, jobs.BotWakeArgs{OrgID: act.OrgID, BotID: botID, InboxID: inboxID})
	})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		log.Printf("[bot-setup] the result of the connection form did not reach the bot: %v", err)
	}
}
