package webfront

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/open-neko/neko/apps/openneko/internal/jobs"
)

func TestNamedBots(t *testing.T) {
	members := []chatBot{{ID: "1", Name: "Mo"}, {ID: "2", Name: "Mochi"}, {ID: "3", Name: "Stock watcher"}}
	for text, want := range map[string]string{
		"hello all":                                  "",
		"@Mochi count the orders":                    "2",
		"@mo and @MOCHI, please":                     "1,2",
		"ask @Stock watcher, then @Mo. Thanks @mo":   "3,1",
		"mail me at amit@mochi.example":              "2",
		"@Mochis are sweets and @Stock watchers too": "",
		"first @Stock watcher\nthen @Mochi":          "3,2",
	} {
		var ids []string
		for _, m := range namedBots(text, members) {
			ids = append(ids, m.ID)
		}
		if got := strings.Join(ids, ","); got != want {
			t.Errorf("%q names %q, want %q", text, got, want)
		}
	}
}

func TestGroupChat(t *testing.T) {
	f, db := signedInChatFront(t)
	a := f.API
	seedRiver(t, db, f)
	a.turnResolve = fixedBackend("http://unused")
	ctx := context.Background()
	const (
		mochi  = "b0a00000-0000-4000-8000-000000000001"
		pixel  = "b0a00000-0000-4000-8000-000000000002"
		theirs = "b0a00000-0000-4000-8000-000000000003"
	)
	seed(t, db, `insert into bot (id, org_id, owner_user_id, name, coat, pattern, instructions) values
		($1, 'org', 'member', 'Mochi', 'ginger', 'solid', 'You keep the stock list.'),
		($2, 'org', 'member', 'Pixel', 'black', 'solid', 'You write the reports.'),
		($3, 'org', 'admin', 'Rex', 'black', 'solid', '')`, mochi, pixel, theirs)
	member := sessionCookie("member")

	if w := call(f, "POST", "/api/v1/group-chats", `{"name":"Stock desk","botIds":["`+mochi+`","`+theirs+`"]}`, member); w.Code != 400 {
		t.Fatalf("a group with a bot of another person: %d %s", w.Code, w.Body)
	}
	if w := call(f, "POST", "/api/v1/group-chats", `{"name":"Stock desk","botIds":["`+mochi+`"]}`, member); w.Code != 400 {
		t.Fatalf("a group of one bot: %d %s", w.Code, w.Body)
	}
	w := call(f, "POST", "/api/v1/group-chats", `{"name":"Stock desk","botIds":["`+mochi+`","`+pixel+`"]}`, member)
	if w.Code != 201 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	group, _ := decode(t, w)["group"].(map[string]any)
	thread, _ := group["threadId"].(string)
	if !isUUID(thread) || !strings.Contains(w.Body.String(), `"name":"Mochi"`) || !strings.Contains(w.Body.String(), `"name":"Pixel"`) {
		t.Fatalf("group %s", w.Body)
	}
	if w := call(f, "GET", "/api/v1/group-chats", "", member); !strings.Contains(w.Body.String(), thread) {
		t.Fatalf("list %s", w.Body)
	}
	if w := call(f, "GET", "/api/v1/group-chats", "", sessionCookie("admin")); strings.Contains(w.Body.String(), thread) {
		t.Fatalf("another person sees the group: %s", w.Body)
	}

	var mu sync.Mutex
	var turns []agentCoreInput
	answer := "Stock is fine."
	a.turnCore = func(ctx context.Context, in agentCoreInput) (axRunResult, error) {
		mu.Lock()
		turns = append(turns, in)
		text := answer
		mu.Unlock()
		return axRunResult{Status: "completed", FinalText: text}, nil
	}
	wakes := func() []string {
		var out []string
		for _, j := range riverQueueJobs(t, db, "bot_wake", "work_run") {
			out = append(out, j.Args)
		}
		return out
	}
	lastTurn := func() agentCoreInput {
		mu.Lock()
		defer mu.Unlock()
		return turns[len(turns)-1]
	}

	t.Run("a message with no name wakes no bot", func(t *testing.T) {
		if w := call(f, "POST", "/api/v1/work/threads/"+thread+"/runs", `{"message":"good morning"}`, member); w.Code != 409 || !strings.Contains(w.Body.String(), "no_bot_named") {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		if w := call(f, "POST", "/api/v1/group-chats/"+thread+"/messages", `{"message":"good morning"}`, member); w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		if w := call(f, "POST", "/api/v1/group-chats/"+thread+"/messages", `{"message":"@Pixel hello"}`, member); w.Code != 409 {
			t.Fatalf("a plain message that names a bot: %d %s", w.Code, w.Body)
		}
		if got := rowText(t, db, `select count(*)::text from work_run where thread_id = $1`, thread); got != "0" || len(wakes()) != 0 {
			t.Fatalf("runs %s, wakes %v", got, wakes())
		}
	})

	t.Run("one name wakes one bot", func(t *testing.T) {
		w := call(f, "POST", "/api/v1/work/threads/"+thread+"/runs", `{"message":"@mochi how is the stock?"}`, member)
		runID, _ := decode(t, w)["runId"].(string)
		if w.Code != 200 || runID == "" {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		if status := waitRun(t, db, runID); status != "completed" {
			t.Fatalf("status %s", status)
		}
		in := lastTurn()
		if in.Bot == nil || in.Bot.BotID != mochi || in.Bot.Wake {
			t.Fatalf("turn of %+v", in.Bot)
		}
		for _, want := range []string{"You are Mochi, the bot of", "<group_chat>", "@Mochi, @Pixel", "You keep the stock list.", "good morning", "@mochi how is the stock?"} {
			if !strings.Contains(in.Prompt, want) {
				t.Errorf("the prompt lacks %q", want)
			}
		}
		if got := rowText(t, db, `select r.kind || ' ' || coalesce(m.author_bot_id::text, '-') from work_run r join work_message m on m.run_id = r.id
			and m.role = 'assistant' where r.id = $1`, runID); got != "bot "+mochi {
			t.Fatalf("run and author: %s", got)
		}
		if len(wakes()) != 0 {
			t.Fatalf("wakes %v", wakes())
		}
		bundle := call(f, "GET", "/api/v1/work/threads/"+thread, "", member).Body.String()
		if !strings.Contains(bundle, `"authorBotId":"`+mochi+`"`) {
			t.Fatalf("the thread does not name the author: %s", bundle)
		}
	})

	t.Run("two names wake two bots, and a bot wakes the bot that it names", func(t *testing.T) {
		mu.Lock()
		answer = "The list is ready. I am @Pixel."
		mu.Unlock()
		w := call(f, "POST", "/api/v1/work/threads/"+thread+"/runs", `{"message":"@Pixel and @Mochi: plan the week. @Rex too."}`, member)
		runID, _ := decode(t, w)["runId"].(string)
		if w.Code != 200 || runID == "" {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		if status := waitRun(t, db, runID); status != "completed" {
			t.Fatalf("status %s", status)
		}
		if in := lastTurn(); in.Bot == nil || in.Bot.BotID != pixel {
			t.Fatalf("the first named bot did not answer: %+v", in.Bot)
		}
		queued := wakes()
		if len(queued) != 1 || !strings.Contains(queued[0], mochi) || !strings.Contains(queued[0], thread) {
			t.Fatalf("wakes after the person's message: %v", queued)
		}
		userMessage := rowText(t, db, `select id::text from work_message where run_id = $1 and role = 'user'`, runID)
		mu.Lock()
		answer = "Plan: count on Monday. @Pixel please check it."
		mu.Unlock()
		wake := jobs.BotWakeArgs{OrgID: "org", BotID: mochi, GroupThreadID: thread, MessageID: userMessage}
		if err := a.BotWake(ctx, wake); err != nil {
			t.Fatal(err)
		}
		if err := a.BotWake(ctx, wake); err != nil {
			t.Fatal(err)
		}
		in := lastTurn()
		if in.Bot == nil || in.Bot.BotID != mochi || !in.Bot.Wake {
			t.Fatalf("the wake is not a turn of Mochi: %+v", in.Bot)
		}
		for _, want := range []string{"<wake>\nThe latest message of this group chat names you.", "Pixel: The list is ready. I am @Pixel.", "plan the week"} {
			if !strings.Contains(in.Prompt, want) {
				t.Errorf("the wake prompt lacks %q", want)
			}
		}
		if n := rowText(t, db, `select count(*)::text from work_run where thread_id = $1 and bot_id = $2 and client_request_id like 'named-%'`, thread, mochi); n != "1" {
			t.Fatalf("named runs of Mochi: %s", n)
		}
		queued = wakes()
		if len(queued) != 2 || !strings.Contains(queued[1], pixel) {
			t.Fatalf("a bot's message did not wake the bot that it names: %v", queued)
		}
	})

	t.Run("a bot outside the group does not wake", func(t *testing.T) {
		message := rowText(t, db, `select id::text from work_message where thread_id = $1 order by created_at limit 1`, thread)
		before := rowText(t, db, `select count(*)::text from work_run where thread_id = $1`, thread)
		if err := a.BotWake(ctx, jobs.BotWakeArgs{OrgID: "org", BotID: theirs, GroupThreadID: thread, MessageID: message}); err != nil {
			t.Fatal(err)
		}
		if after := rowText(t, db, `select count(*)::text from work_run where thread_id = $1`, thread); after != before {
			t.Fatalf("runs %s -> %s", before, after)
		}
	})

	t.Run("two bots of one person cannot share a name", func(t *testing.T) {
		if w := call(f, "PATCH", "/api/v1/bots/"+pixel, `{"name":"mochi"}`, member); w.Code != 409 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	})

	t.Run("the person deletes the group and keeps the bots", func(t *testing.T) {
		if w := call(f, "DELETE", "/api/v1/group-chats/"+thread, "", sessionCookie("admin")); w.Code != 404 {
			t.Fatalf("another person deleted the group: %d", w.Code)
		}
		if w := call(f, "DELETE", "/api/v1/group-chats/"+thread, "", member); w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		if n := rowText(t, db, `select count(*)::text from bot where id in ($1, $2)`, mochi, pixel); n != "2" {
			t.Fatalf("bots left: %s", n)
		}
	})
}
