package webfront

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/open-neko/neko/apps/openneko/internal/llm"
)

var errThreadGone = errors.New("Thread deleted before run start.")

type turnOptions struct {
	OrgID, ThreadID, RunID, Message string
	Channel                         string
	Bot                             bool
	Event, Goal                     string
	Named                           bool
	Setup                           bool
	IncludeUxMetadata               bool
	NativeDelegationOff             bool
	Now                             func() time.Time
	Summarize                       func(ctx context.Context, orgID, prior, transcript string) (string, error)
}

type threadCompaction struct {
	Summary string `json:"summary"`
	// Operator holds the folded messages of the operator, word for word,
	// oldest first. The model compacts only the rest.
	Operator []string `json:"operator,omitempty"`
	// Cards holds the titles of the folded cards, oldest first.
	Cards            []string `json:"cards,omitempty"`
	ThroughMessageID string   `json:"throughMessageId"`
	UpdatedAt        string   `json:"updatedAt"`
	Version          int      `json:"version"`
}

type runActorRow struct {
	UserID, Role string
}

// turnContext is what runChatTurn holds before it starts the agent. AllowedSkills is nil when the run may
// load every skill. Compaction is set only when this turn folded the
// transcript.
type turnContext struct {
	Prompt        string
	Backend       string
	Workspace     agentWorkspace
	Actor         runActorRow
	AllowedSkills []string
	OwnSkills     []string
	HeldActions   heldSet
	Compaction    *threadCompaction
	BackendState  any
	Messages      []transcriptMessage
	Bot           *threadBot
	// Group holds the bots of the group chat that the turn runs in.
	Group      []chatBot
	BotTurn    bool
	BotWake    bool
	Terminal   bool
	WantsCards bool
	RichCards  bool
}

type transcriptMessage struct {
	ID, Role, Content string
	RunID             *string
	// Day is the UTC date of the message, as YYYY-MM-DD.
	Day string
	// Cards holds the titles of the cards shown with the message.
	Cards []string
}

func (a *API) loadTurnContext(ctx context.Context, o turnOptions) (*turnContext, error) {
	channel := orDefault(o.Channel, "web")
	messages, state, ok, err := a.turnTranscript(ctx, o.OrgID, o.ThreadID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errThreadGone
	}
	var bot *threadBot
	if channel == "web" {
		if bot, err = a.runBotFor(ctx, o.OrgID, o.ThreadID, o.RunID); err != nil {
			return nil, err
		}
	}
	ws, err := turnWorkspace(o.OrgID, o.ThreadID, o.RunID)
	if err != nil {
		return nil, err
	}
	if r := a.prefetchKnowledge(ctx, o.OrgID, ws.KnowledgeRoot, false); !r.OK {
		log.Printf("[work-run] org=%s knowledge refresh failed (%s); proceeding with on-disk pack", o.OrgID, r.Error)
	}
	knowledge := readKnowledgePack(ws.KnowledgeRoot)
	act, err := a.runActor(ctx, o.RunID)
	if err != nil {
		return nil, err
	}

	var prior *threadCompaction
	var stored struct {
		Compaction *threadCompaction `json:"compaction"`
	}
	if json.Unmarshal(state, &stored) == nil {
		prior = stored.Compaction
	}
	now := time.Now
	if o.Now != nil {
		now = o.Now
	}
	summarize := o.Summarize
	if summarize == nil {
		summarize = a.compactSummary
	}
	summary, kept, compaction, err := compactTranscript(ctx, o.OrgID, messages, prior, jsTime(now()), summarize)
	if err != nil {
		return nil, err
	}

	ent, err := a.runEntitlement(ctx, o.OrgID, act, "")
	if err != nil {
		return nil, err
	}
	heldSkills, err := a.heldItems(ctx, ent, "skill")
	if err != nil {
		return nil, err
	}
	team, err := a.heldItems(ctx, ent, "team_memory")
	if err != nil {
		return nil, err
	}
	actions, err := a.heldItems(ctx, ent, "action")
	if err != nil {
		return nil, err
	}
	scope := memoryScope{OrgID: o.OrgID, ThreadID: o.ThreadID, RunID: o.RunID, Team: heldList(team)}
	if act.Role == "member" || act.Role == "admin" {
		scope.Layer = act.UserID
	}
	memory, err := a.memoryPromptContext(ctx, scope, o.Message)
	if err != nil {
		return nil, err
	}
	profile, err := a.operatorProfile(ctx, o.OrgID, act.UserID)
	if err != nil {
		return nil, err
	}
	business, err := a.currentBusinessProfile(ctx, o.OrgID)
	if err != nil {
		return nil, err
	}
	terminal, err := a.orgTerminal(ctx, o.OrgID)
	if err != nil {
		return nil, err
	}

	available := listInstalledSkills(ws.SkillsRoot)
	if err := a.syncSkillIndex(ctx, o.OrgID, available); err != nil {
		log.Printf("[work-run] skill index sync failed: %v", err)
	}
	names := make([]string, len(available))
	for i, s := range available {
		names[i] = s.Name
	}
	allowed := runSkillScope(heldList(heldSkills), names, act.Role == "admin" && channel == "web")
	var teamSkills []installedSkill
	for _, s := range available {
		if (allowed == nil || slices.Contains(allowed, s.Name)) && (!sandboxSkills[s.Name] || terminal) {
			teamSkills = append(teamSkills, s)
		}
	}
	skills, allowed, own := runSkillsWithOwn(teamSkills, allowed, ownRunSkills(ws.OrgRoot, act.UserID), terminal)

	prompt := make([]promptMessage, len(kept))
	for i, m := range kept {
		prompt[i] = promptMessage{Role: m.Role, Content: m.Content}
	}
	backendState, _ := jsParse(state)
	var botTurn *botPromptInput
	var botWake bool
	var botGroup []chatBot
	if o.Bot && bot != nil {
		loaded, err := a.loadBotPrompt(ctx, o.OrgID, o.ThreadID, *bot, act.UserID, o.Message+" "+o.Event)
		if err != nil {
			return nil, err
		}
		person, group := loaded.Person, loaded.Group
		if len(group) > 0 {
			authors, err := a.groupAuthors(ctx, o.ThreadID)
			if err != nil {
				return nil, err
			}
			for i, m := range kept {
				prompt[i].Name = pick(m.Role == "user", orDefault(person, "User"), pick(m.Role == "service", "Service", orDefault(authors[m.ID], "A bot")))
			}
			if o.Named && len(kept) > 0 && kept[len(kept)-1].Role == "assistant" {
				loaded.NamedBy = orDefault(authors[kept[len(kept)-1].ID], "A bot")
			}
		}
		var reply *botReply
		var reactions []botReaction
		if o.Event == "" && !o.Setup {
			if reply, err = a.turnReply(ctx, o.OrgID, o.ThreadID, o.RunID, o.Named, *bot, orDefault(person, "the operator")); err != nil {
				return nil, err
			}
			if reactions, err = a.takeReactions(ctx, o.ThreadID, bot.ID, len(group) > 0); err != nil {
				return nil, err
			}
			if len(group) == 0 && !o.Named {
				if loaded.Inbox, err = a.takeWaitingInbox(ctx, o.OrgID, bot.ID, o.RunID); err != nil {
					return nil, err
				}
			}
		}
		loaded.Messages, loaded.CurrentUserMessage, loaded.PriorSummary, loaded.Event = prompt, o.Message, summary, o.Event
		loaded.Named, loaded.Reply, loaded.Reactions = o.Named, reply, reactions
		loaded.SetupStart = o.Setup
		botTurn = &loaded
		botWake, botGroup = o.Event != "" || o.Named || o.Setup, group
	}
	// A task that a bot gave through the door shows its cards in the bot chat.
	forBotChat := false
	if channel == doorChannel {
		if err := a.DB.QueryRow(ctx, `select origin_bot_id is not null from work_thread where org_id = $1 and id = $2`,
			o.OrgID, o.ThreadID).Scan(&forBotChat); err != nil {
			return nil, err
		}
	}
	richCards := channel == "web" || forBotChat
	wantsCards := richCards || channel == "telegram"
	return &turnContext{
		Prompt: buildWorkPrompt(workPromptInput{
			Backend:                   "ax",
			Workspace:                 ws,
			Knowledge:                 knowledge,
			Messages:                  prompt,
			CurrentUserMessage:        o.Message,
			PriorSummary:              summary,
			MemoryContext:             memory,
			Business:                  businessSection(business),
			OperatorProfile:           operatorProfileSection(profile),
			InstalledSkills:           skills,
			WantsCards:                wantsCards,
			IncludeUxMetadata:         o.IncludeUxMetadata,
			RichCards:                 richCards,
			SupportsSkillTool:         true,
			SupportsMemoryTool:        true,
			SupportsWorkflowTool:      true,
			SupportsPolicyTool:        true,
			SupportsClarificationTool: true,
			SupportsNativeDelegation:  !o.NativeDelegationOff,
			InlineTranscript:          true,
			Bot:                       bot,
			BotTurn:                   botTurn,
			FilesEnabled:              strings.TrimSpace(os.Getenv("OPENNEKO_SERVE_URL")) != "",
			ScriptData:                terminal,
		}),
		Backend:       "ax",
		Workspace:     ws,
		Actor:         act,
		AllowedSkills: allowed,
		OwnSkills:     own,
		HeldActions:   actions,
		Compaction:    compaction,
		BackendState:  backendState,
		Messages:      messages,
		Bot:           bot,
		BotTurn:       botTurn != nil,
		BotWake:       botWake,
		Group:         botGroup,
		Terminal:      terminal,
		WantsCards:    wantsCards,
		RichCards:     richCards,
	}, nil
}

// loadBotPrompt reads what a prompt says of a bot: its person, its rules,
// watches, routines, goals, earlier tasks and the notes that fit recall.
func (a *API) loadBotPrompt(ctx context.Context, orgID, threadID string, bot threadBot, userID, recall string) (botPromptInput, error) {
	in := botPromptInput{Bot: bot, Computer: a.computerOn()}
	zone, err := a.personZone(ctx, orgID, userID)
	if err != nil {
		return in, err
	}
	in.Now = personClock(time.Now(), zone)
	if local := personNow(time.Now(), zone); realZone(zone) && homeDaypart(local) == "night" {
		in.NightClock = local.Format("15:04")
	}
	if in.Person, in.Company, err = a.botPromptNames(ctx, orgID, userID); err != nil {
		return in, err
	}
	if in.SetupOpen, err = a.setupOpen(ctx, orgID, bot.ID, userID); err != nil {
		return in, err
	}
	if in.Rules, err = a.botRules(ctx, bot.ID); err != nil {
		return in, err
	}
	if in.Watches, err = a.botWatches(ctx, bot.ID); err != nil {
		return in, err
	}
	if in.Group, err = a.chatMembers(ctx, threadID); err != nil {
		return in, err
	}
	if in.Notes, err = a.botPromptNotes(ctx, bot.ID, recall); err != nil {
		return in, err
	}
	if in.Routines, err = a.heldRoutines(ctx, orgID, bot.ID); err != nil {
		return in, err
	}
	if in.Goals, err = a.botGoals(ctx, bot.ID); err != nil {
		return in, err
	}
	if in.Tasks, err = a.botTasks(ctx, orgID, bot.ID); err != nil {
		return in, err
	}
	err = noRows(a.DB.QueryRow(ctx, `select role_template from operator_profile where org_id = $1 and user_id = $2 limit 1`,
		orgID, userID).Scan(&in.JobTitle))
	return in, err
}

func orDefault(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

func (a *API) turnTranscript(ctx context.Context, orgID, threadID string) ([]transcriptMessage, []byte, bool, error) {
	if !isUUID(threadID) {
		return nil, nil, false, nil
	}
	var state []byte
	err := a.DB.QueryRow(ctx, `select backend_state from work_thread where org_id = $1 and id = $2`, orgID, threadID).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, false, nil
	}
	if err != nil {
		return nil, nil, false, err
	}
	rows, err := a.DB.Query(ctx, `select id::text, role, content, run_id::text, coalesce(author_pack_id, ''),
			to_char(created_at at time zone 'UTC', 'YYYY-MM-DD') from work_message
		where org_id = $1 and thread_id = $2 order by created_at`, orgID, threadID)
	if err != nil {
		return nil, nil, false, err
	}
	var packIDs []string
	messages, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (transcriptMessage, error) {
		var m transcriptMessage
		var pack string
		err := row.Scan(&m.ID, &m.Role, &m.Content, &m.RunID, &pack, &m.Day)
		packIDs = append(packIDs, pack)
		return m, err
	})
	if err != nil {
		return nil, nil, false, err
	}
	cards, err := a.threadCardText(ctx, orgID, threadID)
	if err != nil {
		return nil, nil, false, err
	}
	labels := map[string]string{}
	for i, m := range messages {
		if shown := cards[deref(m.RunID)]; m.Role == "assistant" && shown.Text != "" {
			messages[i].Content = strings.TrimRight(m.Content, "\n") + "\n\n" + shown.Text
			messages[i].Cards = shown.Titles
			delete(cards, deref(m.RunID))
		}
		if m.Role != "service" {
			continue
		}
		if _, ok := labels[packIDs[i]]; !ok {
			_, labels[packIDs[i]], _ = a.packService(ctx, orgID, packIDs[i])
		}
		messages[i].Content = packServiceQuote(labels[packIDs[i]], m.Content)
	}
	return messages, state, true, err
}

// cardTextChars is the most of one card that a later turn reads.
const cardTextChars = 6000

// runCards holds the cards of one run as a model reads them.
type runCards struct {
	Text   string
	Titles []string
}

// cardText is one card as a model reads it: the title, the rows of the
// table and the callout.
func cardText(source string) (text, title string) {
	parsed, err := jsParse([]byte(source))
	card, ok := parsed.(*jsObj)
	if err != nil || !ok {
		return "", ""
	}
	var parts []string
	for _, key := range []string{"title", "table", "callout"} {
		if text, _ := card.vals[key].(string); jsTrim(text) != "" {
			parts = append(parts, jsTrim(text))
		}
	}
	if len(parts) == 0 {
		return "", ""
	}
	title, _ = card.vals["title"].(string)
	return "[Card shown]\n" + truncateUTF16Units(strings.Join(parts, "\n"), cardTextChars), jsTrim(title)
}

// threadCardText gives the cards of each run of a chat as text. The reply
// of a run holds only its sentences, so a later turn reads the cards here.
func (a *API) threadCardText(ctx context.Context, orgID, threadID string) (map[string]runCards, error) {
	rows, err := a.DB.Query(ctx, `select e.run_id::text, s from work_run_event e,
			jsonb_array_elements_text(case when jsonb_typeof(e.payload->'source') = 'array' then e.payload->'source' else '[]' end) with ordinality c(s, n)
		where e.org_id = $1 and e.thread_id = $2 and e.kind = 'surface' order by e.id, c.n`, orgID, threadID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]runCards{}
	for rows.Next() {
		var run, source string
		if err := rows.Scan(&run, &source); err != nil {
			return nil, err
		}
		text, title := cardText(source)
		if text == "" {
			continue
		}
		c := out[run]
		c.Text = strings.TrimPrefix(c.Text+"\n\n"+text, "\n\n")
		if title != "" {
			c.Titles = append(c.Titles, title)
		}
		out[run] = c
	}
	return out, rows.Err()
}

func (a *API) threadBotFor(ctx context.Context, orgID, threadID string) (*threadBot, error) {
	var b threadBot
	err := a.DB.QueryRow(ctx, `select id::text, name, instructions from bot where org_id = $1 and thread_id = $2
		order by created_at limit 1`, orgID, threadID).Scan(&b.ID, &b.Name, &b.Instructions)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &b, err
}

func (a *API) runActor(ctx context.Context, runID string) (runActorRow, error) {
	var user, role *string
	err := a.DB.QueryRow(ctx, `select actor_user_id, actor_role from work_run where id::text = $1 limit 1`, runID).Scan(&user, &role)
	if errors.Is(err, pgx.ErrNoRows) {
		return runActorRow{}, nil
	}
	return runActorRow{UserID: deref(user), Role: deref(role)}, err
}

// runEntitlement gives what a run holds. A run with a user holds the user's
// items. A member role without a user marks an unlinked channel sender, who
// holds nothing. A service run of a pack's workflow holds only that pack's
// items; any other service run holds everything.
func (a *API) runEntitlement(ctx context.Context, orgID string, act runActorRow, workflowID string) (actor, error) {
	if act.UserID != "" {
		role, err := a.role(ctx, orgID, act.UserID)
		return actor{OrgID: orgID, UserID: act.UserID, Admin: role == "admin"}, err
	}
	if act.Role != "" && act.Role != "service" && act.Role != "admin" {
		return actor{OrgID: orgID}, nil
	}
	if workflowID != "" {
		packs, err := a.packsContaining(ctx, orgID, "workflow", workflowID)
		if err != nil {
			return actor{}, err
		}
		if len(packs) > 0 {
			return actor{OrgID: orgID, PackID: slices.Min(packs)}, nil
		}
	}
	return actor{OrgID: orgID, Admin: true}, nil
}

func heldList(h heldSet) []string {
	if h.All {
		return nil
	}
	out := make([]string, 0, len(h.IDs))
	for id := range h.IDs {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

// runSkillScope gives the skills that a run may load. An admin's web run
// gets what its groups hold; nil means every skill.
func runSkillScope(held, installed []string, admin bool) []string {
	if admin && held == nil {
		return nil
	}
	list := held
	if list == nil {
		list = installed
	}
	return append([]string{}, list...)
}

func (a *API) orgTerminal(ctx context.Context, orgID string) (bool, error) {
	if strings.TrimSpace(os.Getenv("OPENNEKO_SANDBOX_URL")) == "" {
		return false, nil
	}
	var raw []byte
	err := a.DB.QueryRow(ctx, `select config from llm_provider_config where org_id = $1 and scope = 'agent' limit 1`, orgID).Scan(&raw)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	var cfg map[string]any
	_ = json.Unmarshal(raw, &cfg)
	if cfg["terminal"] == false {
		return false, nil
	}
	state, _ := a.sandboxEgress(ctx, false)
	return egressAllowsTerminal(state), nil
}

var unsafeSegmentPattern = regexp.MustCompile(`[^a-zA-Z0-9._-]`)

// turnWorkspace is ensureWorkWorkspace() in packages/llm/src/work/workspace.ts.
func turnWorkspace(orgID, threadID, runID string) (agentWorkspace, error) {
	r, err := orgWorkspace(orgID)
	if err != nil {
		return agentWorkspace{}, err
	}
	run := filepath.Join(r.Runs, unsafeSegmentPattern.ReplaceAllString(runID, "_"))
	ws := agentWorkspace{
		OrgRoot: r.Org, SkillsRoot: r.Skills, MemoryRoot: r.Memory, KnowledgeRoot: r.Knowledge,
		UploadsRoot: r.Uploads, RunsRoot: r.Runs,
		ThreadUploadsRoot: filepath.Join(r.Uploads, unsafeSegmentPattern.ReplaceAllString(threadID, "_")),
		RunRoot:           run, ArtifactRoot: filepath.Join(run, "artifacts"), BinRoot: filepath.Join(run, "bin"),
	}
	for _, dir := range []string{ws.ThreadUploadsRoot, ws.RunRoot, ws.ArtifactRoot, ws.BinRoot} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return ws, err
		}
	}
	return ws, nil
}

var knowledgeSnapshotFiles = []string{"tables.json", "namespaces.json", "insights.json", "syntax.json", "INDEX.md", "mode.json"}

// readKnowledgePack reads the snapshot when it is whole, else the loose files.
func readKnowledgePack(root string) knowledgePack {
	files := map[string]string{}
	if snap := readKnowledgeSnapshot(root); snap != nil {
		files = snap.Files
	}
	read := func(name string) string {
		if text, ok := files[name]; ok {
			return text
		}
		raw, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			return "{}\n"
		}
		return string(raw)
	}
	k := knowledgePack{Mode: "legacy", Tables: read("tables.json"), Namespaces: read("namespaces.json"),
		Insights: read("insights.json"), Syntax: read("syntax.json")}
	var mode struct {
		Mode any `json:"mode"`
	}
	if json.Unmarshal([]byte(read("mode.json")), &mode) == nil && mode.Mode == "agentic" {
		k.Mode = "agentic"
	}
	return k
}

var (
	installedFrontmatter = regexp.MustCompile(`^---\s*\n((?s:.*?))\n---`)
	installedDescription = regexp.MustCompile(`(?m)^description:\s*([^\r\n\x{2028}\x{2029}]+)`)
	compactAfterValue    = envCount("OPENNEKO_COMPACT_AFTER_MESSAGES", 40)
	keepLastValue        = envCount("OPENNEKO_COMPACT_KEEP_LAST", 12)
)

// listInstalledSkills is listInstalledSkills() in packages/llm/src/work/workspace.ts.
func listInstalledSkills(root string) []installedSkill {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	var out []installedSkill
	for _, name := range names {
		md, err := os.ReadFile(filepath.Join(root, name, "SKILL.md"))
		if err != nil {
			continue
		}
		fm := installedFrontmatter.FindStringSubmatch(string(md))
		if fm == nil {
			continue
		}
		desc := ""
		if d := installedDescription.FindStringSubmatch(fm[1]); d != nil {
			desc = jsTrim(d[1])
		}
		out = append(out, installedSkill{Name: name, Description: desc})
	}
	return out
}

func envCount(name string, fallback int) int {
	n, err := strconv.ParseFloat(strings.TrimSpace(os.Getenv(name)), 64)
	if err != nil || n == 0 || n != n {
		return fallback
	}
	return int(n)
}

func compactTranscript(ctx context.Context, orgID string, messages []transcriptMessage, prior *threadCompaction, now string,
	summarize func(ctx context.Context, orgID, prior, transcript string) (string, error)) (string, []transcriptMessage, *threadCompaction, error) {
	found := -1
	if prior != nil {
		found = slices.IndexFunc(messages, func(m transcriptMessage) bool { return m.ID == prior.ThroughMessageID })
	}
	if found < 0 {
		prior = nil
	}
	pending := messages[found+1:]
	if len(pending) <= compactAfterValue {
		if prior == nil {
			return "", pending, nil, nil
		}
		return prior.promptText(), pending, nil, nil
	}
	fold, kept := pending[:len(pending)-keepLastValue], pending[len(pending)-keepLastValue:]
	turns := make([]string, len(fold))
	var previous string
	var operator, cards []string
	if prior != nil {
		previous, operator, cards = prior.Summary, slices.Clone(prior.Operator), slices.Clone(prior.Cards)
	}
	for i, m := range fold {
		turns[i] = pick(m.Role == "user", "Operator", pick(m.Role == "service", "Service", "Agent")) + ": " + m.Content
		if text := jsTrim(m.Content); m.Role == "user" && text != "" {
			operator = append(operator, pick(m.Day == "", "", "["+m.Day+"] ")+truncateUTF16Units(text, operatorMessageChars))
		}
		for _, title := range m.Cards {
			cards = append(cards, pick(m.Day == "", "", "["+m.Day+"] ")+title)
		}
	}
	summary, err := summarize(ctx, orgID, previous, strings.Join(turns, "\n\n"))
	if err != nil {
		return "", nil, nil, err
	}
	c := &threadCompaction{Summary: summary, Operator: keepNewest(operator, operatorKeptChars), Cards: keepNewest(cards, cardTitlesKeptChars), ThroughMessageID: fold[len(fold)-1].ID, UpdatedAt: now, Version: 2}
	return c.promptText(), kept, c, nil
}

const (
	// operatorMessageChars is the most of one folded message of the
	// operator that stays word for word.
	operatorMessageChars = 1500
	// operatorKeptChars is the most of all such messages of one chat. Past
	// it the oldest go, and only the summary holds them.
	operatorKeptChars = 12000
	// cardTitlesKeptChars is the most of the titles of the folded cards.
	cardTitlesKeptChars = 3000
)

// keepNewest drops the oldest lines until the rest fits in limit characters.
func keepNewest(lines []string, limit int) []string {
	total := 0
	for i := len(lines) - 1; i >= 0; i-- {
		if total += len(lines[i]) + 1; total > limit {
			return lines[i+1:]
		}
	}
	return lines
}

// promptText is the folded part of a chat as the agent reads it: the
// summary of the model, then the words of the operator.
func (c *threadCompaction) promptText() string {
	text := c.Summary
	if len(c.Operator) > 0 {
		text += "\n\nThe earlier messages of the operator, word for word, oldest first:\n" + strings.Join(c.Operator, "\n")
	}
	if len(c.Cards) > 0 {
		text += "\n\nThe tables and charts that the earlier answers showed, by title, oldest first:\n" + strings.Join(c.Cards, "\n")
	}
	return text
}

var compactorProgram = llm.Program{
	Signature:   `priorSummary?:string "summary so far, absent on the first fold", transcript:string "older conversation turns to fold in" -> summary:string "dense factual summary, at most 1600 characters"`,
	Instruction: "You compact an OpenNeko analyst conversation so it can continue without the full transcript. Fold the prior summary and the new turns into one dense, factual summary (at most 1,600 characters) capturing only what later turns need. The operator's own messages stay word for word next to your summary, so name their goals and standing asks in brief and give the space to the rest: key findings, metrics, and figures surfaced; decisions and actions taken (including approved/rejected actions); data sources, entities, and time ranges examined; open/pending items; and the current focus. No greetings, no meta-commentary, no markdown headers — just the substance.",
}

func (a *API) compactSummary(ctx context.Context, orgID, prior, transcript string) (string, error) {
	values := map[string]any{"transcript": transcript}
	if prior != "" {
		values["priorSummary"] = prior
	}
	res, err := a.hostCalls().Generate(ctx, orgID, "compact", compactorProgram, values)
	if err != nil {
		return "", err
	}
	return jsTrim(jsValueString(res.Outputs["summary"])), nil
}
