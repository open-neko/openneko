package webfront

import (
	"testing"
	"time"
)

func TestPersonClock(t *testing.T) {
	now := time.Date(2026, 12, 28, 3, 1, 0, 0, time.UTC)
	for name, tc := range map[string]struct{ zone, want string }{
		"a known zone gives the local weekday and hour": {"Asia/Kolkata", "Monday 2026-12-28 08:31, the local time of Asia/Kolkata, early in the morning"},
		"a zone behind UTC is still the day before":     {"America/Los_Angeles", "Sunday 2026-12-27 19:01, the local time of America/Los_Angeles, in the evening"},
		"no zone gives UTC":                             {"", "Monday 2026-12-28 03:01 UTC"},
		"an unknown zone gives UTC":                     {"Mars/Olympus", "Monday 2026-12-28 03:01 UTC"},
		"the zone of the server is not a person's zone": {"Local", "Monday 2026-12-28 03:01 UTC"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := personClock(now, tc.zone); got != tc.want {
				t.Fatalf("personClock = %q, want %q", got, tc.want)
			}
		})
	}
}
