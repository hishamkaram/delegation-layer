package guardian

import (
	"errors"
	"testing"
	"time"

	guardianrecordfixture "github.com/hishamkaram/delegation-layer/internal/guardian/internal/recordfixture"
	guardiantimeline "github.com/hishamkaram/delegation-layer/internal/guardian/internal/testsupport/timeline"
	guardianwire "github.com/hishamkaram/delegation-layer/internal/guardian/internal/wire"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
)

// A durable Wait winner that differs from the observed Wait is kept: the
// guardian reports the invariant fault once, stops retrying, and still runs
// its release boundary exactly once (#253).
func TestLifetimeGuardianKeepsConflictingWaitWinnerAndReleases(t *testing.T) {
	f := newLifetimeGuardianTestFixture(t)
	f.records.Configure(func(script *guardianrecordfixture.Script) {
		script.WorkerWaitConflictResult = lifetimerecord.LifetimeWorkerWaitExitError
	})
	f.callMust(t, "hello", f.message(guardianwire.Hello, 0, 0))
	f.callMust(t, "close", f.message(guardianwire.Close, 0, 0))
	f.worker.Release()
	err := f.waitRun(t)
	if !errors.Is(err, task.ErrLifetimeRecordConflict) || !errors.Is(err, task.ErrInvariantFault) {
		t.Fatalf("Run error = %v, want the reported Wait conflict", err)
	}
	if waits := f.records.RecordedWorkerWaits(); len(waits) != 1 {
		t.Fatalf("Wait writes = %d, want one write and no retry over the kept winner", len(waits))
	}
	if destroy, release := f.scope.DisposalCounts(); destroy != 1 || release != 1 {
		t.Fatalf("scope disposal = destroy %d release %d, want 1/1", destroy, release)
	}
	guardiantimeline.AssertOrder(t, f.timeline.Snapshot(), "termination-record", "worker-wait-record", "scope-destroy", "scope-release", "release")
}

// The store keeps the winner's observation time on an exact replay, so a
// winner that differs only in ObservedAt is this guardian's own Wait.
func TestLifetimeGuardianAcceptsWaitReplayWithWinnerTimestamp(t *testing.T) {
	f := newLifetimeGuardianTestFixture(t)
	f.records.Configure(func(script *guardianrecordfixture.Script) {
		script.WorkerWaitObservedAt = time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC).Format(time.RFC3339Nano)
	})
	f.callMust(t, "hello", f.message(guardianwire.Hello, 0, 0))
	f.callMust(t, "close", f.message(guardianwire.Close, 0, 0))
	f.worker.Release()
	if err := f.waitRun(t); err != nil {
		t.Fatalf("run: %v", err)
	}
	if waits := f.records.RecordedWorkerWaits(); len(waits) != 1 {
		t.Fatalf("Wait writes = %d, want the replayed winner accepted once", len(waits))
	}
}
