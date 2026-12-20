package wire

import (
	"testing"
	"time"

	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
)

func TestRetentionStatusWireRoundTripAndValidation(t *testing.T) {
	due := time.Date(2026, 12, 13, 1, 2, 3, 4, time.UTC)
	started := due.Add(-hostretention.Interval)
	status := hostretention.Status{State: hostretention.Idle, OlderThan: "30d", NextDueAt: &due, LastRun: &hostretention.Run{
		StartedAt: started, FinishedAt: started.Add(time.Second), Cutoff: started.Add(-30 * 24 * time.Hour),
		Outcome: hostretention.Skipped, ReasonCode: "runtime_transition_pending", NextAction: "rerun_prune",
		Counts: hostretention.Counts{Retired: 1, CleanupPending: 1}, Refusals: map[string]int{"too_recent": 3},
	}}
	decoded, err := EncodeRetention(status).Value()
	if err != nil || decoded.State != status.State || !decoded.NextDueAt.Equal(due) || !decoded.LastRun.Cutoff.Equal(status.LastRun.Cutoff) ||
		decoded.LastRun.Counts != status.LastRun.Counts || decoded.LastRun.Refusals["too_recent"] != 3 || decoded.LastRun.ReasonCode != status.LastRun.ReasonCode {
		t.Fatalf("round trip = %+v %v", decoded, err)
	}
	for name, invalid := range map[string]Retention{
		"unknown state":       {State: "sleeping", OlderThan: "30d"},
		"enabled without age": {State: hostretention.Idle},
		"disabled with age":   {State: hostretention.Disabled, OlderThan: "30d"},
		"unknown outcome":     {State: hostretention.Idle, OlderThan: "30d", LastRun: &RetentionRun{StartedAt: "2026-12-12T00:00:00Z", FinishedAt: "2026-12-12T00:00:01Z", Outcome: "partial"}},
		"bad time":            {State: hostretention.Idle, OlderThan: "30d", NextDueAt: "tomorrow"},
	} {
		if _, err := invalid.Value(); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}
