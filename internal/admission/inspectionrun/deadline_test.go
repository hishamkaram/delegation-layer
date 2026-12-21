package inspectionrun

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/internal/prooffixture"
	admissionpollfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/pollfixture"
	admissionruntimefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	admissionstagefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/stagefixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	supervisortimeout "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// withExpiredCompletedInspection runs the check on a managed inspection whose result and
// lifetime are recorded and whose admission deadline has passed, so its
// replay is decided by one bounded post-deadline read.
func withExpiredCompletedInspection(t *testing.T, check func(t *testing.T, store *taskdir.Store, operation *inspectionop.Operation)) {
	t.Helper()
	store := supervisorfixtureinspection.NewInspectionStore(t)
	bound, _, _ := admissionruntimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	// Bind the supervisor outside the clock used for journal deadlines.
	synctest.Test(t, func(t *testing.T) {
		createdAt := time.Now().UTC().Add(-inspectioncontract.AdmissionTimeout - time.Minute)
		operation := admissionpollfixture.NewInspectionPollTestOperationAtWithOwnership(t, store, bound, createdAt, taskmeta.RunnerOwnershipManaged)
		admissionpollfixture.Complete(t, operation)
		admissionpollfixture.CompleteInspectionPollTestLifetime(t, operation, lifetimerecord.LifetimeTerminationCompleted)
		if !operation.Expired(time.Now()) {
			t.Fatal("fixture operation has not expired")
		}
		check(t, store, operation)
	})
}

// The initial recorded-facts scan of an expired inspection whose read meets
// its deadline and then fails its proof returns that failed proof, not
// admission expiry. The retry repeats the proof, and only then is the
// recorded outcome, here the expiry itself, reported.
func TestExpiredInspectionReplayKeepsAFailedProofBesideTheDeadline(t *testing.T) {
	withExpiredCompletedInspection(t, func(t *testing.T, store *taskdir.Store, operation *inspectionop.Operation) {
		store.SetFaultInjector(&prooffixture.DeadlineFault{At: prooffixture.LifetimeLaunchReadLock, Wait: supervisortimeout.InspectionStatusWatchdog + 200*time.Millisecond})
		t.Cleanup(func() { store.SetFaultInjector(nil) })
		facts, _, err := RunInspectionContext(t.Context(), operation, nil, "", store.Root, admissionstagefixture.DiscardStageCleanup)
		prooffixture.RequireDeadlineBesideFailedProof(t, "expired replay", facts, err)
		store.SetFaultInjector(nil)
		facts, _, err = RunInspectionContext(t.Context(), operation, nil, "", store.Root, admissionstagefixture.DiscardStageCleanup)
		if !errors.Is(err, inspectioncontract.ErrAdmissionExpired) || errors.Is(err, prooferr.ErrUncertainDurability) || facts != nil {
			t.Fatalf("expired replay retry = %s, %v; want the proven expiry", facts, err)
		}
	})
}

func TestExpiredInspectionReplayKeepsUnlockFault(t *testing.T) {
	withExpiredCompletedInspection(t, func(t *testing.T, store *taskdir.Store, operation *inspectionop.Operation) {
		prooffixture.FailDeadlineUnlock(t, store, operation, prooffixture.LifetimeLaunchReadLock, supervisortimeout.InspectionStatusWatchdog+200*time.Millisecond)
		facts, _, err := RunInspectionContext(t.Context(), operation, nil, "", store.Root, admissionstagefixture.DiscardStageCleanup)
		prooffixture.RequireDeadlineAndUnlockFault(t, facts, err)
	})
}
