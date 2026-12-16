package webfront

import (
	"testing"
	"time"
)

func TestPersonEvents(t *testing.T) {
	f, db := signedInChatFront(t)
	a := f.API
	sub, stop := a.subscribePerson("org")
	t.Cleanup(stop)
	next := func(want string) personEvent {
		t.Helper()
		deadline := time.After(10 * time.Second)
		for {
			select {
			case e := <-sub.events:
				if e.Type == want {
					return e
				}
			case <-deadline:
				t.Fatalf("no %q event", want)
			}
		}
	}
	next("resync")

	const runID = "50000000-0000-4000-8000-0000000000e1"
	seed(t, db, `insert into work_run (id, org_id, thread_id, backend, status, actor_user_id, actor_role)
		values ($1, 'org', $2, 'ax', 'running', 'member', 'member')`, runID, threadMine)
	if e := next("run"); e.Thread != threadMine || e.Run != runID || e.Status != "running" || e.Org != "org" {
		t.Fatalf("run start: %+v", e)
	}
	seed(t, db, `update work_run set status = 'completed', finished_at = now() where id = $1`, runID)
	if e := next("run"); e.Status != "completed" {
		t.Fatalf("run end: %+v", e)
	}
	seed(t, db, `insert into bot (org_id, owner_user_id, name, coat, pattern) values ('org', 'member', 'Yuki', 'white', 'solid')`)
	if e := next("bots"); e.User != "member" {
		t.Fatalf("bot change: %+v", e)
	}
	a.notifyPerson(t.Context(), "org", "member", "computer")
	if e := next("computer"); e.User != "member" {
		t.Fatalf("computer change: %+v", e)
	}

	seed(t, db, `insert into processing_job (org_id, kind, trigger) values ('org', 'business_profile_build', 'test')`)
	if e := next("profile"); e.User != "" || e.Thread != "" {
		t.Fatalf("profile build: %+v", e)
	}
	seed(t, db, `insert into processing_job (org_id, kind, trigger) values ('org', 'other_kind', 'test')`)
	select {
	case e := <-sub.events:
		if e.Type == "profile" {
			t.Fatal("a job of another kind sent a profile event")
		}
	case <-time.After(2 * time.Second):
	}

	other, stopOther := a.subscribePerson("other-org")
	t.Cleanup(stopOther)
	a.notifyPerson(t.Context(), "org", "member", "computer")
	next("computer")
	select {
	case e := <-other.events:
		if e.Type != "resync" {
			t.Fatalf("another organization got %+v", e)
		}
	default:
	}
}
