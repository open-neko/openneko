package webfront

import (
	"context"
	"strings"
	"testing"

	"github.com/open-neko/neko/apps/openneko/internal/packs"
)

func unreachableSource(t *testing.T, x *uninstallFixture) {
	t.Helper()
	const dead = "http://127.0.0.1:1"
	seed(t, x.f.API.DB, `update data_source set graphql_url = $1 where org_id = 'org'`, dead)
	seed(t, x.f.API.DB, `update pack_install set config = jsonb_set(config, '{_runtime,source,graphqlUrl}', to_jsonb($1::text)) where id = $2`, dead, x.install)
}

func TestPackPlanWithAnUnreachableSourceReportsNoDrift(t *testing.T) {
	x := newUninstallFixture(t)
	unreachableSource(t, x)
	plan, reached, err := x.f.API.packPlanReach(context.Background(), "org", slackBundle(t))
	if err != nil {
		t.Fatal(err)
	}
	if reached {
		t.Fatal("the plan reached a data connection that does not answer")
	}
	if drift := driftWords(plan.Entries); len(drift) != 0 {
		t.Fatalf("a stale login reads as drift: %v", drift)
	}
	review, err := x.f.API.packReview(context.Background(), "org", "slack", "admin", jsObjOf("operation", "configure"), "configure")
	if err != nil {
		t.Fatalf("review: %v", err)
	}
	if got := jsStringOrEmpty(review.vals["sourceUnreachable"]); got != "OpenNeko cannot connect to the Slack data connection. Check the login in the pack settings." {
		t.Fatalf("review message: %q", got)
	}
}

func TestPackStatusSaysAtOnceWhenTheLoginOfItsSourceFails(t *testing.T) {
	x := newUninstallFixture(t)
	status := func() map[string]any {
		t.Helper()
		w := call(x.f, "GET", "/api/v1/admin/packs/slack/status", "", x.admin)
		if w.Code != 200 {
			t.Fatalf("status: %d %s", w.Code, w.Body.String())
		}
		return decode(t, w)
	}
	if got := status()["sourceUnreachable"]; got != nil {
		t.Fatalf("a source that answers: %v", got)
	}
	x.gj.mu.Lock()
	x.gj.loginDown = true
	x.gj.mu.Unlock()
	if got := status()["sourceUnreachable"]; got != "OpenNeko cannot connect to the Slack data connection. Check the login in the pack settings." {
		t.Fatalf("a source whose login fails: %v", got)
	}
	review, err := x.f.API.packReview(context.Background(), "org", "slack", "admin", jsObjOf("operation", "configure"), "configure")
	if err != nil {
		t.Fatalf("review: %v", err)
	}
	if got := jsStringOrEmpty(review.vals["sourceUnreachable"]); got != "OpenNeko cannot connect to the Slack data connection. Check the login in the pack settings." {
		t.Fatalf("review message: %q", got)
	}
}

func TestPackStatusShowsOneCurrentReason(t *testing.T) {
	x := newUninstallFixture(t)
	const old = "DeepORG did not list its tables, so the pack cannot check its table names; try again."
	seed(t, x.f.API.DB, `update pack_install set last_error = $1 where id = $2`, old, x.install)
	status := func() map[string]any {
		t.Helper()
		w := call(x.f, "GET", "/api/v1/admin/packs/slack/status", "", x.admin)
		if w.Code != 200 {
			t.Fatalf("status: %d %s", w.Code, w.Body.String())
		}
		return decode(t, w)
	}
	stored := func() any {
		t.Helper()
		var v *string
		if err := x.f.API.DB.QueryRow(context.Background(), `select last_error from pack_install where id = $1`, x.install).Scan(&v); err != nil {
			t.Fatal(err)
		}
		if v == nil {
			return nil
		}
		return *v
	}
	x.gj.mu.Lock()
	x.gj.loginDown = true
	x.gj.mu.Unlock()
	if got := status(); got["lastError"] != nil || got["sourceUnreachable"] == nil {
		t.Fatalf("a source whose login fails: %v", got)
	}
	if stored() != old {
		t.Fatal("a failed check cleared the stored reason")
	}
	x.gj.mu.Lock()
	x.gj.loginDown = false
	x.gj.mu.Unlock()
	if got := status(); got["lastError"] != nil || got["sourceUnreachable"] != nil {
		t.Fatalf("a source that answers again: %v", got)
	}
	if got := stored(); got != nil {
		t.Fatalf("stored reason after a check that succeeds: %v", got)
	}
}

func TestPackWithAnUnreachableSourceCanBeRemoved(t *testing.T) {
	x := newUninstallFixture(t)
	unreachableSource(t, x)
	w := call(x.f, "POST", "/api/v1/admin/packs/slack/uninstall", `{"idempotencyKey":"k-unreachable"}`, x.admin)
	if w.Code != 200 {
		t.Fatalf("uninstall: %d %s", w.Code, w.Body.String())
	}
	got := decode(t, w)
	if got["status"] != "removed" || !strings.HasPrefix(jsStringOrEmpty(jsValueOf(got["warning"])), "OpenNeko could not reach the data connection of the pack. Its read-only data source and saved queries stay in DeepORG.") {
		t.Fatalf("removal: %v", got)
	}
	if len(x.gj.take()) != 0 {
		t.Fatal("OpenNeko changed DeepORG")
	}
}

func TestConfigureKeepsTheVersionOfTheShippedBundle(t *testing.T) {
	shipped := &packs.Bundle{Manifest: &packs.Manifest{Metadata: packs.Metadata{Version: "0.4.11"}}}
	uploaded := &packs.Bundle{Manifest: shipped.Manifest, Upload: &packs.Upload{}}
	for _, c := range []struct {
		requested, installed string
		bundle               *packs.Bundle
		want                 bool
	}{
		{"0.4.11", "0.4.9", shipped, true},
		{"", "0.4.9", shipped, true},
		{"0.4.9", "0.4.9", shipped, true},
		{"0.4.10", "0.4.9", shipped, false},
		{"0.4.11", "0.4.9", uploaded, false},
	} {
		if got := configureVersion(c.requested, c.installed, c.bundle); got != c.want {
			t.Errorf("configure %s over %s (uploaded %v) = %v", c.requested, c.installed, c.bundle.Upload != nil, got)
		}
	}
}

func TestPackSourceLabelAndDriftUsePlainWords(t *testing.T) {
	packCatalogFront(t)
	bundle, err := packBundle("org", "magento", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := packSourceLabel(bundle); got != "store database" {
		t.Fatalf("source label: %q", got)
	}
	got := driftWords([]packs.PlanEntry{
		{Action: "conflict", Kind: packs.KindWorkflow, TargetRef: "magento_daily_brief", Reason: "user_modified"},
		{Action: "noop", Kind: packs.KindMetric, TargetRef: "orders_placed"},
		{Action: "conflict", Kind: packs.KindSource, TargetRef: "magento_analytics", Reason: "target_missing"},
	})
	if strings.Join(got, "; ") != "the workflow magento daily brief was changed outside the pack; the data source magento analytics is missing" {
		t.Fatalf("drift: %q", got)
	}
}
