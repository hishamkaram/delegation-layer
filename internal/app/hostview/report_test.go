package hostview_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/hostview"
	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
)

func TestRetentionStatusShowsSavedCadenceAndPausedGuidance(t *testing.T) {
	due := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	report := &hostretention.Status{
		State: hostretention.Idle, Source: hostretention.Saved, OlderThan: "30d", NextDueAt: &due,
		LastRun: &hostretention.Run{
			StartedAt: due.Add(-hostretention.Interval - time.Minute), FinishedAt: due.Add(-hostretention.Interval),
			Outcome: hostretention.Completed, Counts: hostretention.Counts{Examined: 3, Eligible: 2, Retired: 2, Reclaimed: 1, CleanupPending: 1, Refused: 1},
			Refusals: map[string]int{"too_recent": 1},
		},
	}
	for _, tc := range []struct {
		status *hostretention.Status
		human  []string
		json   []string
	}{
		{
			report,
			[]string{"retention state=idle source=saved older_than=30d", "next_due_at=2026-12-13T10:00:00Z", "retired=2 reclaimed=1 refused=1 cleanup_pending=1 faulted=0", "examined=3 eligible=2"},
			[]string{`"source":"saved"`, `"older_than":"30d"`, `"next_due_at":"2026-12-13T10:00:00Z"`, `"retired":2`},
		},
		{
			&hostretention.Status{State: hostretention.Paused, Source: hostretention.Saved, OlderThan: "1d", Reason: "retention_run_failed", NextAction: "stop_and_report"},
			[]string{"retention state=paused source=saved", "reason=retention_run_failed", "next_action=stop_and_report"},
			[]string{`"state":"paused"`, `"source":"saved"`, `"reason":"retention_run_failed"`, `"next_action":"stop_and_report"`},
		},
		{
			&hostretention.Status{State: hostretention.Unknown, Reason: "retention_policy_invalid", NextAction: "stop_and_report"},
			[]string{"retention state=unknown reason=retention_policy_invalid next_action=stop_and_report"},
			[]string{`"state":"unknown"`, `"reason":"retention_policy_invalid"`, `"next_action":"stop_and_report"`},
		},
	} {
		t.Run(tc.status.State, func(t *testing.T) {
			response := &hostview.Response{State: "ready", Retention: tc.status}
			var output strings.Builder
			hostview.WriteHuman(&output, response)
			for _, want := range tc.human {
				if !strings.Contains(output.String(), want) {
					t.Errorf("missing %q from %q", want, output.String())
				}
			}
			data, err := json.Marshal(response)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range tc.json {
				if !strings.Contains(string(data), want) {
					t.Errorf("missing %q from %s", want, data)
				}
			}
		})
	}
}
