package webfront

import (
	"context"
	"slices"
	"sort"
	"strings"
)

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
	return []toolDef{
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
