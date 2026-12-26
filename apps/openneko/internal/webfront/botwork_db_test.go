package webfront

import (
	"context"
	"strings"
	"testing"
)

func TestBotFindsEarlierWork(t *testing.T) {
	f, db := signedInChatFront(t)
	a := f.API
	ctx := context.Background()
	const (
		keeper     = "b0a00000-0000-4000-8000-000000000001"
		purchasing = "b0a00000-0000-4000-8000-000000000002"
		stranger   = "b0a00000-0000-4000-8000-000000000003"
		chatBuy    = "b0a10000-0000-4000-8000-000000000002"
		chatOther  = "b0a10000-0000-4000-8000-000000000003"
		group      = "b0a10000-0000-4000-8000-000000000004"
		list       = "b0a20000-0000-4000-8000-000000000001"
		secret     = "b0a20000-0000-4000-8000-000000000002"
		listRun    = "b0a30000-0000-4000-8000-000000000001"
	)
	seed(t, db, `insert into work_thread (id, org_id, created_by_user_id, channel, title) values
		($1, 'org', 'member', 'web', 'Purchasing'), ($2, 'org', 'admin', 'web', 'Payroll'), ($3, 'org', 'member', 'group', 'Ops desk')`,
		chatBuy, chatOther, group)
	seed(t, db, `insert into bot (id, org_id, owner_user_id, name, coat, pattern, instructions, thread_id) values
		($1, 'org', 'member', 'Stock keeper', 'ginger', 'solid', '', $4),
		($2, 'org', 'member', 'Purchasing', 'black', 'solid', '', $5),
		($3, 'org', 'admin', 'Payroll', 'white', 'solid', '', $6)`, keeper, purchasing, stranger, threadMine, chatBuy, chatOther)
	seed(t, db, `insert into work_thread (id, org_id, created_by_user_id, channel, title, origin_bot_id) values
		($1, 'org', 'member', 'door', 'Products with no stock that open orders promise', $3),
		($2, 'org', 'admin', 'door', 'Salaries of the warehouse staff', $4)`, list, secret, keeper, stranger)
	seed(t, db, `insert into work_run (id, org_id, thread_id, backend, status) values ($1, 'org', $2, 'test', 'completed')`, listRun, list)
	seed(t, db, `insert into work_message (org_id, thread_id, run_id, role, content) values
		('org', $1, $2, 'user', 'Build a list of products that have no stock but are promised in open orders.'),
		('org', $1, $2, 'assistant', '76 products have zero stock on hand but are still promised in open sales orders.'),
		('org', $3, null, 'user', 'List the salaries of the warehouse staff.'),
		('org', $3, null, 'assistant', 'The warehouse staff salaries total 412,000.'),
		('org', $4, null, 'user', 'Keep the hitch rack supplier on the watch list.')`, list, listRun, secret, chatBuy)
	seed(t, db, `insert into work_run_event (org_id, thread_id, run_id, kind, payload) values ('org', $1, $2, 'surface',
		'{"type":"surface","messages":[{"createSurface":{"components":[{"component":"Table","rows":[{"c0":"Half-Finger Gloves, M","c1":"11,825"},{"c0":"Touring Pedal","c1":"438"}]}]}}]}')`,
		list, listRun)

	const reportRun = "b0a30000-0000-4000-8000-000000000002"
	seed(t, db, `insert into work_run (id, org_id, thread_id, backend, status) values ($1, 'org', $2, 'test', 'completed')`, reportRun, chatBuy)
	seed(t, db, `insert into work_message (org_id, thread_id, run_id, role, content) values
		('org', $1, $2, 'assistant', 'Two purchase orders are late.')`, chatBuy, reportRun)
	seed(t, db, `insert into work_run_event (org_id, thread_id, run_id, kind, payload) values ('org', $1, $2, 'surface', jsonb_build_object(
		'type', 'surface', 'source', jsonb_build_array($3::text)))`, chatBuy, reportRun,
		`{"title":"Late purchase orders","table":"PO | Vendor\n25 | Lakewood Bicycle\n31 | Vista Road Bikes","callout":"Lakewood Bicycle is 40 days late."}`)

	search := func(botID, user, thread, query string) string {
		t.Helper()
		in := agentCoreInput{OrgID: "org", ThreadID: thread, Bot: &botCoreInput{BotID: botID, Actor: runActorRow{UserID: user}}}
		for _, d := range a.botMemoryTools(in) {
			if d.name == "search_chat" {
				res, err := d.call(ctx, jsObjOf("query", query))
				if err != nil || res.isError {
					t.Fatalf("search_chat: %s %v", res.text, err)
				}
				return res.text
			}
		}
		t.Fatal("no tool search_chat")
		return ""
	}
	open := func(botID, user, taskID string) toolResult {
		t.Helper()
		in := agentCoreInput{OrgID: "org", ThreadID: group, Bot: &botCoreInput{BotID: botID, Actor: runActorRow{UserID: user}}}
		for _, d := range a.botDoorTools(in) {
			if d.name == "get_task_result" {
				res, err := d.call(ctx, jsObjOf("task_id", taskID))
				if err != nil {
					t.Fatal(err)
				}
				return res
			}
		}
		t.Fatal("no tool get_task_result")
		return toolResult{}
	}

	t.Run("a bot lists its tasks from every chat", func(t *testing.T) {
		tasks, err := a.botTasks(ctx, "org", keeper)
		if err != nil || len(tasks) != 1 || tasks[0].ID != list {
			t.Fatalf("tasks %+v %v", tasks, err)
		}
	})

	t.Run("another bot of the same person finds the list in a group", func(t *testing.T) {
		found := search(purchasing, "member", group, "products with no stock promised in orders")
		if !strings.Contains(found, `"task_id":"`+list+`"`) || !strings.Contains(found, `"bot":"Stock keeper"`) || !strings.Contains(found, "76 products") {
			t.Fatalf("search: %s", found)
		}
		if res := open(purchasing, "member", list); res.isError || !strings.Contains(res.text, "76 products") || !strings.Contains(res.text, `"task_id":"`+list+`"`) {
			t.Fatalf("the list did not open: %s", res.text)
		}
	})

	t.Run("a word that only a card row holds finds the task", func(t *testing.T) {
		if found := search(keeper, "member", group, "touring pedal"); !strings.Contains(found, `"task_id":"`+list+`"`) {
			t.Fatalf("search: %s", found)
		}
	})

	t.Run("a word that only a card of a chat message holds finds the message", func(t *testing.T) {
		if found := search(keeper, "member", group, "lakewood"); !strings.Contains(found, "Two purchase orders are late") || !strings.Contains(found, `"chat":"Purchasing"`) {
			t.Fatalf("search: %s", found)
		}
	})

	t.Run("a later turn reads the card of an earlier reply", func(t *testing.T) {
		messages, _, _, err := a.turnTranscript(ctx, "org", chatBuy)
		if err != nil {
			t.Fatal(err)
		}
		var report string
		for _, m := range messages {
			if m.Role == "assistant" {
				report = m.Content
			}
		}
		want := "Two purchase orders are late.\n\n[Card shown]\nLate purchase orders\nPO | Vendor\n25 | Lakewood Bicycle\n31 | Vista Road Bikes\nLakewood Bicycle is 40 days late."
		if report != want {
			t.Fatalf("report: %q", report)
		}
	})

	t.Run("a message from the chat of another bot of the person is found", func(t *testing.T) {
		if found := search(keeper, "member", group, "hitch rack supplier"); !strings.Contains(found, "watch list") || !strings.Contains(found, `"chat":"Purchasing"`) {
			t.Fatalf("search: %s", found)
		}
	})

	t.Run("the work of another person stays closed", func(t *testing.T) {
		if found := search(keeper, "member", group, "salaries warehouse staff"); strings.Contains(found, secret) || strings.Contains(found, "412,000") {
			t.Fatalf("a bot found the task of another person: %s", found)
		}
		if found := search(stranger, "admin", chatOther, "products with no stock promised in orders"); strings.Contains(found, list) || strings.Contains(found, "76 products") {
			t.Fatalf("the bot of another person found the list: %s", found)
		}
		if res := open(stranger, "admin", list); !res.isError {
			t.Fatalf("the bot of another person opened the list: %s", res.text)
		}
	})
}
