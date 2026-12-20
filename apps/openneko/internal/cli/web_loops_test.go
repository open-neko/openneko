package cli

import (
	"slices"
	"testing"

	"github.com/open-neko/neko/apps/openneko/internal/webfront"
)

func loopNames(loops []webLoop) []string {
	names := make([]string, len(loops))
	for i, l := range loops {
		names[i] = l.name
	}
	return names
}

func TestTheDefaultWebStartsTheSameTimers(t *testing.T) {
	want := []string{"channel-inbound", "pack-oauth-refresh", "workflow-scheduler", "run-reconcile", "knowledge-refresh", "subscription-manager"}
	if got := loopNames(webLoops(&webfront.API{}, false)); !slices.Equal(got, want) {
		t.Fatalf("default loops = %v, want %v", got, want)
	}
}

func TestAnOutsideSchedulerStopsTheTimedSweeps(t *testing.T) {
	got := loopNames(webLoops(&webfront.API{}, true))
	for _, name := range []string{"pack-oauth-refresh", "workflow-scheduler", "run-reconcile"} {
		if slices.Contains(got, name) {
			t.Errorf("the external mode starts %s", name)
		}
	}
	if want := []string{"channel-inbound", "knowledge-refresh", "subscription-manager"}; !slices.Equal(got, want) {
		t.Fatalf("external loops = %v, want %v", got, want)
	}
}
