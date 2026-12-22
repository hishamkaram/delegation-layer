package retention

import (
	"testing"
	"time"
)

func TestV2RejectsImpossibleCountsWhileKeepingResumedRetirementsAndLegacy(t *testing.T) {
	when := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name   string
		counts Counts
		valid  bool
	}{
		{"retirement without examination", Counts{Retired: 1}, false},
		{"eligibility without examination", Counts{Eligible: 1}, false},
		{"refused and eligible", Counts{Examined: 1, Eligible: 1, Refused: 1}, false},
		{"previously retired but blocked now", Counts{Examined: 1, Retired: 1, Refused: 1}, true},
		{"reclaimed from prior runs", Counts{Reclaimed: 3}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := Run{StartedAt: when, FinishedAt: when, Outcome: Completed, Counts: tc.counts}
			if tc.counts.Refused != 0 {
				run.Refusals = map[string]int{"queue_unobserved": 1}
			}
			status := Status{State: Idle, OlderThan: "30d", Source: Saved, LastRun: &run}
			if ValidObservation(status) != tc.valid {
				t.Fatalf("unexpected v2 validation for %+v", tc.counts)
			}
			if !Valid(status) {
				t.Fatal("changed legacy decoding")
			}
		})
	}
}
