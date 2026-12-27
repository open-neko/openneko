package webfront

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestHomeBasis(t *testing.T) {
	at := func(hour int) time.Time { return time.Date(2026, 12, 28, hour, 30, 0, 0, time.UTC) }
	last := "2026-12-28T03:00:00.000Z"
	quiet := []botSummary{{ID: "a", LastMessageAt: &last}}
	if homeBasis(at(8), quiet) != homeBasis(at(6), quiet) {
		t.Error("the same part of the day gave a new basis")
	}
	for name, other := range map[string]string{
		"a new part of the day": homeBasis(at(10), quiet),
		"a new day":             homeBasis(at(8).Add(24*time.Hour), quiet),
		"a waiting decision":    homeBasis(at(8), []botSummary{{ID: "a", LastMessageAt: &last, NeedsYou: true}}),
		"an unread report":      homeBasis(at(8), []botSummary{{ID: "a", LastMessageAt: &last, Unread: true}}),
		"a failed run":          homeBasis(at(8), []botSummary{{ID: "a", LastMessageAt: &last, LastRunFailed: true}}),
		"a new message":         homeBasis(at(8), []botSummary{{ID: "a"}}),
	} {
		if other == homeBasis(at(8), quiet) {
			t.Errorf("%s kept the basis", name)
		}
	}
	if homeBasis(at(8), []botSummary{{ID: "a", LastMessageAt: &last, Running: true}}) != homeBasis(at(8), quiet) {
		t.Error("a run in progress gave a new basis")
	}
}

func TestCleanHomeLine(t *testing.T) {
	if got := cleanHomeLine("  \"**Quiet** night.\n PO 1 ships Tuesday.\"  "); got != "Quiet night. PO 1 ships Tuesday." {
		t.Errorf("clean: %q", got)
	}
	if got := cleanHomeLine(strings.Repeat("word ", 100)); len([]rune(got)) > homeLineMax {
		t.Errorf("a long line stayed long: %d", len([]rune(got)))
	}
}

func TestHomeLineRoute(t *testing.T) {
	f, db, g := hostFront(t)
	member := sessionCookie("member")
	seedPrimary(t, db, "openai", "gpt-5", `{}`, `{"apiKey":"k"}`)
	if w := call(f, "GET", "/api/v1/bots/home-line", "", nil); w.Code != 302 {
		t.Fatalf("anonymous: %d %s", w.Code, w.Body)
	}
	const thread = "b7000000-0000-4000-8000-000000000001"
	seed(t, db, `insert into work_thread (id, org_id, created_by_user_id, title, last_message_at) values ($1, 'org', 'member', 'Purchasing', now())`, thread)
	seed(t, db, `insert into bot (org_id, owner_user_id, name, coat, pattern, thread_id, is_default) values ('org', 'member', 'Neko', 'snow', 'patch', null, true),
		('org', 'member', 'Purchasing watcher', 'ginger', 'solid', $1, false)`, thread)
	seed(t, db, `insert into work_message (org_id, thread_id, role, content) values ('org', $1, 'user', 'late AGAIN?'),
		('org', $1, 'assistant', '**378** vendor orders are late.')`, thread)
	seed(t, db, `update app_user set time_zone = 'Asia/Kolkata' where id = 'member'`)
	seed(t, db, `update bot set seen_at = now() - interval '1 hour' where thread_id = $1`, thread)
	seed(t, db, `update work_thread set last_message_at = now() where id = $1`, thread)

	read := func() (string, bool) {
		w := call(f, "GET", "/api/v1/bots/home-line", "", member)
		var got struct {
			Line    string
			Pending bool
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
			t.Fatalf("home line: %d %s", w.Code, w.Body)
		}
		return got.Line, got.Pending
	}
	g.reply = map[string]any{"line": `"378 vendor orders are late. The chase note is ready."`}
	if line, pending := read(); line != "" || !pending {
		t.Fatalf("first read: %q pending %v", line, pending)
	}
	deadline := time.Now().Add(10 * time.Second)
	var line string
	for time.Now().Before(deadline) {
		if got, pending := read(); !pending {
			line = got
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if line != "378 vendor orders are late. The chase note is ready." {
		t.Fatalf("line: %q", line)
	}
	if g.count() != 1 {
		t.Fatalf("model calls: %d", g.count())
	}
	g.mu.Lock()
	raw, _ := json.Marshal(g.calls[0].request)
	g.mu.Unlock()
	for _, want := range []string{"Purchasing watcher", "has not read its latest report", "the person has written nothing since this report", "378 vendor orders are late.", "late AGAIN?", "the local time of Asia/Kolkata"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("the model did not get %q: %s", want, raw)
		}
	}
	if read(); g.count() != 1 {
		t.Errorf("an unchanged state asked the model again: %d", g.count())
	}

	seed(t, db, `insert into work_message (org_id, thread_id, role, content, created_at) values ('org', $1, 'assistant', 'Litware answered.', now() + interval '1 minute')`, thread)
	seed(t, db, `update work_thread set last_message_at = now() + interval '1 minute' where id = $1`, thread)
	if line, pending := read(); line != "" || !pending {
		t.Errorf("a new report kept the old line: %q pending %v", line, pending)
	}
	for time.Now().Before(deadline) && g.count() < 2 {
		time.Sleep(50 * time.Millisecond)
	}
	if g.count() != 2 {
		t.Errorf("a new report did not ask the model again: %d", g.count())
	}
}
