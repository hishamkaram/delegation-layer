package schedulerretention

import (
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/prunepolicy"
	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"

	"github.com/hishamkaram/delegation-layer/internal/app/hostview"
)

func TestSchedulerStatusHumanOutputShowsRetention(t *testing.T) {
	finished := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	due := finished.Add(hostretention.Interval)
	var output strings.Builder
	hostview.WriteHuman(&output, &hostview.Response{State: "ready", Retention: &hostretention.Status{
		State: hostretention.Idle, OlderThan: "30d", NextDueAt: &due,
		LastRun: &hostretention.Run{FinishedAt: finished, Outcome: hostretention.Skipped, ReasonCode: "runtime_transition_pending", NextAction: prunepolicy.NextRerun, Counts: hostretention.Counts{CleanupPending: 1}},
	}})
	want := "retention state=idle older_than=30d next_due_at=2026-12-13T10:00:00Z last_outcome=skipped last_finished_at=2026-12-12T10:00:00Z retired=0 reclaimed=0 refused=0 cleanup_pending=1 faulted=0 reason_code=runtime_transition_pending last_next_action=rerun_prune\n"
	if !strings.Contains(output.String(), want) {
		t.Fatalf("human status = %q", output.String())
	}
	output.Reset()
	hostview.WriteHuman(&output, &hostview.Response{State: "ready", Retention: &hostretention.Status{State: hostretention.Unknown, Reason: "retention_unobserved"}})
	if !strings.Contains(output.String(), "retention state=unknown reason=retention_unobserved\n") {
		t.Fatalf("unknown human status = %q", output.String())
	}
}
