package webfront

import (
	"context"
	"encoding/json"
	"fmt"
	"mime"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/open-neko/neko/apps/openneko/internal/packs"
)

// approvalFacts is what an approval card shows first. OpenNeko takes it
// from the action kind and the payload, never from the model's text.
type approvalFacts struct {
	Headline string   `json:"headline"`
	Lines    []string `json:"lines"`
	Flags    []string `json:"flags"`
	Plain    bool     `json:"plain,omitempty"`
	Handoff  bool     `json:"handoff,omitempty"`
}

const (
	factLinesMax  = 10
	factValueMax  = 160
	factDepthMax  = 4
	factLongValue = 400
)

var actionLabels = map[string]string{
	"send_webhook":          "Send a webhook",
	"user_admin":            "Change a user",
	"group_admin":           "Change a group",
	"channel_admin":         "Change a channel setting",
	"data_source_admin":     "Change a data source",
	"source_config_admin":   "Change the DeepORG config",
	"code_create_issue":     "File an issue",
	"code_draft_patch":      "Draft a code patch",
	graphjinAPIMutationKind: "Act in a company system",
}

// approvalEnv is what an approval card needs from the org: its own email
// domains, the hosts that executed actions reached before, and the labels
// that installed pack actions declare.
type approvalEnv struct {
	domains []string
	known   func(string) bool
	labels  map[string]string
	// handoffs holds, for each installed handoff action, the handoff kinds
	// that its pack declares, and records the record label of each kind.
	handoffs map[string][]string
	records  map[string]map[string]string
}

func (e approvalEnv) label(kind string) string {
	if label := e.labels[kind]; label != "" {
		return label
	}
	if label := builtinActionWords()[kind].Label; label != "" {
		return label
	}
	return actionLabel(kind)
}

func actionLabel(kind string) string {
	if label, ok := actionLabels[kind]; ok {
		return label
	}
	words := strings.FieldsFunc(kind, func(r rune) bool { return r == '_' || r == '.' || r == ':' || r == '-' })
	if len(words) == 0 {
		return "Run an action"
	}
	text := strings.ToLower(strings.Join(words, " "))
	return strings.ToUpper(text[:1]) + text[1:]
}

// apiActionTitle is the summary of an API operation, or its name in words.
func apiActionTitle(summary, operation string) string {
	if t := strings.TrimSuffix(strings.TrimSpace(summary), "."); t != "" {
		return t
	}
	return actionLabel(operation)
}

func idField(key string) bool {
	lower := strings.ToLower(key)
	return lower == "id" || strings.HasSuffix(lower, "_id") || strings.HasSuffix(key, "Id")
}

// fieldLabel is the title of a field from the OpenAPI file, or its name in
// words.
func fieldLabel(key string, titles map[string]any) string {
	if t, ok := titles[key].(string); ok && strings.TrimSpace(t) != "" {
		return strings.TrimSpace(t)
	}
	return actionLabel(key)
}

type factLeaf struct {
	key   string
	value any
	depth int
}

func factLeaves(v any, key string, depth int, out *[]factLeaf) {
	switch x := v.(type) {
	case *jsObj:
		for _, k := range x.ordered() {
			factLeaves(x.vals[k], k, depth+1, out)
		}
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			factLeaves(x[k], k, depth+1, out)
		}
	case []any:
		for _, item := range x {
			factLeaves(item, key, depth, out)
		}
	case nil:
	default:
		*out = append(*out, factLeaf{key, x, depth})
	}
}

func factValue(v any) string {
	s := jsValueString(v)
	if n := utf8.RuneCountInString(s); n > factLongValue {
		return fmt.Sprintf("%d characters", n)
	}
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > factValueMax {
		s = string([]rune(s)[:factValueMax]) + "…"
	}
	return s
}

var (
	addressParser   = mail.AddressParser{WordDecoder: &mime.WordDecoder{}}
	recipientFields = map[string]string{"to": "To", "cc": "Cc", "bcc": "Bcc", "reply_to": "Reply-To", "replyto": "Reply-To",
		"recipient": "To", "recipients": "To"}
)

// addressList reads one address or a comma list; nil when s is not a
// list of email addresses.
func addressList(s string) []string {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "@") {
		return nil
	}
	list, err := addressParser.ParseList(s)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, a := range list {
		out = append(out, strings.ToLower(a.Address))
	}
	return out
}

func addressDomain(address string) string {
	_, domain, ok := strings.Cut(address, "@")
	if !ok {
		return ""
	}
	return strings.ToLower(domain)
}

func urlHost(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(strings.ToLower(s), "http://") && !strings.HasPrefix(strings.ToLower(s), "https://") {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

type factRecipient struct{ field, address string }

// rawRecipients reads the recipients and the subject from the message
// itself, as the mail service sends to the headers of raw and not to any
// other field.
func rawRecipients(raw string) ([]factRecipient, string, bool) {
	msg, err := decodeRawMessage(raw)
	if err != nil {
		return nil, "", false
	}
	var out []factRecipient
	for _, field := range []string{"To", "Cc", "Bcc", "Reply-To"} {
		value := msg.Header.Get(field)
		if strings.TrimSpace(value) == "" {
			continue
		}
		list, err := addressParser.ParseList(value)
		if err != nil {
			return nil, "", false
		}
		for _, a := range list {
			out = append(out, factRecipient{field, strings.ToLower(a.Address)})
		}
	}
	subject, err := (&mime.WordDecoder{}).DecodeHeader(msg.Header.Get("Subject"))
	if err != nil {
		subject = msg.Header.Get("Subject")
	}
	return out, subject, true
}

// buildApprovalFacts names what is unusual from the org's approval env.
func buildApprovalFacts(kind string, payload any, env approvalEnv) approvalFacts {
	orgDomains, knownHost := env.domains, env.known
	if !packs.IsCoreActionKind(kind) {
		if f, ok := changesetFacts(payload); ok {
			return f
		}
		handoff := jsStringOrEmpty(jsGet(payload, "handoff_kind"))
		if f, ok := handoffFacts(payload, env.records[kind][handoff]); ok && slices.Contains(env.handoffs[kind], handoff) {
			return f
		}
	}
	f := approvalFacts{Headline: env.label(kind), Lines: []string{}, Flags: []string{}}
	facts := payload
	var labels map[string]any
	var display []any
	api := kind == graphjinAPIMutationKind
	if api {
		// The card names the action in plain words and shows the facts that
		// the agent gave, or the request fields under their titles.
		operation, _ := jsGet(payload, "operation").(string)
		title, _ := jsGet(payload, "title").(string)
		f.Headline = factValue(apiActionTitle(title, operation))
		facts = jsGet(payload, "body")
		if o, ok := jsGet(payload, "labels").(*jsObj); ok {
			labels = o.vals
		}
		display, _ = jsGet(payload, "display").([]any)
	}
	var leaves []factLeaf
	factLeaves(facts, "", 0, &leaves)
	flag := func(s string) {
		if !slices.Contains(f.Flags, s) {
			f.Flags = append(f.Flags, s)
		}
	}
	var recipients []factRecipient
	var hosts, channels []string
	subject := ""
	shown := 0
	for _, leaf := range leaves {
		s, isText := leaf.value.(string)
		lower := strings.ToLower(leaf.key)
		switch {
		case isText && lower == "raw":
			found, subj, ok := rawRecipients(s)
			if !ok {
				flag("OpenNeko cannot read the recipients of this email")
				continue
			}
			recipients, subject = append(recipients, found...), subj
			continue
		case isText && recipientFields[lower] != "":
			for _, address := range addressList(s) {
				recipients = append(recipients, factRecipient{recipientFields[lower], address})
			}
		case isText && lower == "channel":
			channels = append(channels, strings.TrimSpace(s))
		}
		if leaf.depth <= factDepthMax && leaf.key != "" && !(api && idField(leaf.key)) {
			label := leaf.key
			if api {
				label = fieldLabel(leaf.key, labels)
			}
			shown++
			if len(f.Lines) < factLinesMax {
				f.Lines = append(f.Lines, label+": "+factValue(leaf.value))
			}
		}
		if !isText {
			continue
		}
		if recipientFields[lower] == "" {
			for _, address := range addressList(s) {
				if domain := addressDomain(address); domain != "" && !slices.Contains(orgDomains, domain) {
					flag("Goes to an outside domain: " + domain)
				}
			}
		}
		if host := urlHost(s); host != "" {
			if !slices.Contains(hosts, host) {
				hosts = append(hosts, host)
			}
			flag("Reaches the host " + host)
			if knownHost != nil && !knownHost(host) {
				flag("No earlier action reached " + host)
			}
		}
		if (lower == "role" || lower == "roles" || lower == "newrole") && strings.EqualFold(strings.TrimSpace(s), "admin") {
			flag("Gives the admin role")
		}
	}
	var recipientLines, addresses []string
	for _, r := range recipients {
		domain := addressDomain(r.address)
		line := r.field + ": " + r.address
		if !slices.Contains(orgDomains, domain) {
			line += " (outside domain " + domain + ")"
			flag("Goes to an outside domain: " + domain)
		}
		recipientLines = append(recipientLines, line)
		if !slices.Contains(addresses, r.address) {
			addresses = append(addresses, r.address)
		}
	}
	if subject != "" {
		recipientLines = append(recipientLines, "Subject: "+factValue(subject))
	}
	f.Lines = append(recipientLines, f.Lines...)
	if len(display) > 0 {
		f.Lines, shown = []string{}, 0
		for _, item := range display {
			f.Lines = append(f.Lines, jsStringOrEmpty(jsGet(item, "label"))+": "+jsStringOrEmpty(jsGet(item, "value")))
		}
	}
	switch {
	case len(addresses) > 0:
		f.Headline += ": " + factValue(strings.Join(addresses, ", "))
	case len(hosts) > 0:
		f.Headline += ": " + strings.Join(hosts, ", ")
	case len(channels) > 0:
		f.Headline += ": " + factValue(strings.Join(channels, ", "))
	}
	if shown > factLinesMax {
		f.Lines = append(f.Lines, fmt.Sprintf("%d more fields in the details", shown-factLinesMax))
	}
	return f
}

func (a *API) orgEmailDomains(ctx context.Context, orgID string) []string {
	var domains []string
	rows, err := a.DB.Query(ctx, `select distinct lower(split_part(email, '@', 2)) from app_user where org_id = $1 and email like '%@%'`, orgID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	for rows.Next() {
		var d string
		if rows.Scan(&d) == nil && d != "" {
			domains = append(domains, d)
		}
	}
	return domains
}

func (a *API) knownActionHost(ctx context.Context, orgID string) func(string) bool {
	return func(host string) bool {
		var seen bool
		_ = a.DB.QueryRow(ctx, `select exists (select 1 from action_request where org_id = $1 and status = 'executed'
			and payload::text ~* $2)`, orgID, `://([^/@"\\]*@)?`+regexp.QuoteMeta(host)+`([:/?#"\\]|$)`).Scan(&seen)
		return seen
	}
}

func (a *API) approvalEnv(ctx context.Context, orgID string) approvalEnv {
	env := approvalEnv{domains: a.orgEmailDomains(ctx, orgID), known: a.knownActionHost(ctx, orgID), labels: a.packActionLabels(ctx, orgID)}
	env.handoffs, env.records = a.packHandoffKinds(ctx, orgID)
	return env
}

func (a *API) packHandoffKinds(ctx context.Context, orgID string) (map[string][]string, map[string]map[string]string) {
	out, records := map[string][]string{}, map[string]map[string]string{}
	rows, err := a.DB.Query(ctx, `select kind, definition from pack_action_definition where org_id = $1 and enabled`, orgID)
	if err != nil {
		return out, records
	}
	defer rows.Close()
	for rows.Next() {
		var kind string
		var raw []byte
		var def changesetDefinition
		if rows.Scan(&kind, &raw) == nil && json.Unmarshal(raw, &def) == nil && def.role() == adapterHandoff {
			out[kind] = def.Adapter.HandoffKinds
			records[kind] = def.Adapter.RecordLabels
		}
	}
	return out, records
}

func (a *API) packActionLabels(ctx context.Context, orgID string) map[string]string {
	labels := map[string]string{}
	rows, err := a.DB.Query(ctx, `select kind, definition->>'label' from pack_action_definition where org_id = $1 and definition ? 'label'`, orgID)
	if err != nil {
		return labels
	}
	defer rows.Close()
	for rows.Next() {
		var kind, label string
		if rows.Scan(&kind, &label) == nil {
			labels[kind] = label
		}
	}
	return labels
}

func (a *API) approvalFactsFor(ctx context.Context, orgID, kind string, payload any) approvalFacts {
	return buildApprovalFacts(kind, payload, a.approvalEnv(ctx, orgID))
}

func (a *API) withApprovalFacts(ctx context.Context, orgID string, list []actionRequestOut) {
	env := a.approvalEnv(ctx, orgID)
	for i := range list {
		payload, _ := jsParse(list[i].Payload)
		facts := buildApprovalFacts(list[i].Kind, payload, env)
		list[i].Facts = &facts
	}
}
