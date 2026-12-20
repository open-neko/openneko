package webfront

import (
	"context"
	"testing"

	"github.com/open-neko/neko/apps/openneko/internal/testpg"
)

func TestUndoOfAChangeWithNoRequestIsForAdministrators(t *testing.T) {
	db := testpg.Migrated(t)
	seedOrg(t, db)
	a := &API{Gate: &Gate{}, DB: db}
	member, admin := "member", "admin"
	for who, want := range map[*string]bool{&member: false, &admin: true, nil: false} {
		visible, err := a.undoVisibility(context.Background(), &actionRequestRecord{OrgID: "org", ActorUserID: who}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := visible("", "", ""); got != want {
			t.Errorf("%v: sees a change with no request: %v", who, got)
		}
	}
}
