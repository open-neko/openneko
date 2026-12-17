package webfront

import (
	"os"
	"testing"
)

func TestBackfillUndoRemovesOnlyUntouchedThreadBots(t *testing.T) {
	_, db := memoryFront(t)
	ctx := t.Context()
	seed(t, db, `create table if not exists schema_migrations (name text primary key, applied_at timestamptz not null default now())`)
	seed(t, db, `insert into schema_migrations (name, applied_at) values ('0113_bot_backfill.sql', now() - interval '30 days') on conflict do nothing`)
	bot := func(name, extra string) string {
		thread := rowText(t, db, `insert into work_thread (org_id, title, channel, created_by_user_id, backend_state)
			values ('org', $1, 'web', 'admin', '{}') returning id::text`, name)
		id := rowText(t, db, `insert into bot (org_id, owner_user_id, name, coat, pattern, thread_id, updated_at)
			select 'org', 'admin', $1, 'snow', 'solid', $2::uuid, applied_at from schema_migrations where name = '0113_bot_backfill.sql'
			returning id::text`, name, thread)
		if extra != "" {
			seed(t, db, extra, id)
		}
		return thread
	}
	old := bot("Old thread", "")
	bot("Renamed", `update bot set updated_at = now() where id = $1`)
	bot("Default", `update bot set is_default = true where id = $1`)
	bot("Instructed", `update bot set instructions = 'Be brief.' where id = $1`)
	bot("Remembers", `insert into bot_memory (org_id, bot_id, text) values ('org', $1, 'A note.')`)
	bot("Ruled", `insert into bot_rule (org_id, bot_id, text, kind) values ('org', $1, 'Ask first.', 'ask_first')`)
	seed(t, db, `insert into work_message (org_id, thread_id, role, content) values ('org', $1, 'user', 'hello')`, old)

	sql, err := os.ReadFile("../../assets/migrations/0174_bot_backfill_undo.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, string(sql)); err != nil {
		t.Fatal(err)
	}
	if got := rowText(t, db, `select string_agg(name, ',' order by name) from bot where org_id = 'org' and owner_user_id = 'admin'
		and name in ('Old thread', 'Renamed', 'Default', 'Instructed', 'Remembers', 'Ruled')`); got != "Default,Instructed,Remembers,Renamed,Ruled" {
		t.Errorf("bots that stay: %s", got)
	}
	if got := rowText(t, db, `select count(*)::text from work_thread t join work_message m on m.thread_id = t.id where t.id = $1`, old); got != "1" {
		t.Errorf("the old thread keeps its message: %s", got)
	}
}
