package rebootproof

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rebootjournal"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rebootrelease"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"
)

// RequireSealed proves the predecessor carries a valid seal,
// no outcome, a closed lifetime, and a released runner lease.
func RequireSealed(t *testing.T, td, successor *taskdir.TaskDir, req *taskspec.TaskRecord) {
	t.Helper()
	rebootjournal.RequireClosed(t, td)
	inspection, err := td.Inspect()
	if err != nil || !inspection.SealExists || inspection.OutcomeExists || inspection.Publication != task.PublicationPending {
		t.Fatalf("inspection = %+v err=%v, want valid seal without outcome", inspection, err)
	}
	released, err := td.RunnerLeaseReleased()
	if err != nil || !released {
		t.Fatalf("runner lease released=%t err=%v, want released", released, err)
	}
	rebootrelease.RequireBusy(t, successor, req)
}

// RequireOrphan proves the predecessor carries a pending payload
// without a seal or outcome, a closed lifetime, and a released runner lease.
func RequireOrphan(t *testing.T, td, successor *taskdir.TaskDir, req *taskspec.TaskRecord) {
	t.Helper()
	rebootjournal.RequireClosed(t, td)
	inspection, err := td.Inspect()
	if err != nil || inspection.Publication != task.PublicationPending || inspection.SealExists || inspection.OutcomeExists || inspection.PayloadBasename != "result.txt" {
		t.Fatalf("inspection = %+v err=%v, want pending orphan payload", inspection, err)
	}
	released, err := td.RunnerLeaseReleased()
	if err != nil || !released {
		t.Fatalf("runner lease released=%t err=%v, want released", released, err)
	}
	rebootrelease.RequireBusy(t, successor, req)
}

// RequireOutcomeUnavailable checks the existing refusal identity: the
// predecessor has sealed evidence but no authoritative terminal outcome.
func RequireOutcomeUnavailable(t *testing.T, consumer string, err error) {
	t.Helper()
	causeassert.Reject(t, consumer, err, task.ErrSessionBusy)
	if err == nil || !strings.Contains(err.Error(), "no authoritative terminal outcome") {
		t.Fatalf("%s = %v, want outcome-unavailable refusal", consumer, err)
	}
}
