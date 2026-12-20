package inspectionproof

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	admissionpollfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/pollfixture"
	admissionruntimefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"golang.org/x/sys/unix"
)

var errUnexpectedInspectionLifetimeOwner = errors.New("inspection decision acquired lifetime owner")

type rejectInspectionLifetimeOwnerOpen struct {
	faultfixture.BaseFaultInjector
}

func (rejectInspectionLifetimeOwnerOpen) OnLockFileBarrier(string) error {
	return nil
}

func (rejectInspectionLifetimeOwnerOpen) OnLockParentDirBarrier(string) error {
	return nil
}

// OnFlock rejects any acquisition of the owner lock: reopening it issues no
// barrier, so the acquisition is the observable step.
func (rejectInspectionLifetimeOwnerOpen) OnFlock(path string, operation int) error {
	if filepath.Base(path) == ".lifetime-owner.lock" && operation != unix.LOCK_UN {
		return errUnexpectedInspectionLifetimeOwner
	}
	return nil
}

func TestInspectionAdmissionDecisionDoesNotAcquireLifetimeOwner(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	bound, _, _ := admissionruntimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	operation := admissionpollfixture.NewInspectionPollTestOperationAtWithOwnership(t, store, bound, time.Now().UTC(), taskmeta.RunnerOwnershipManaged)
	admissionpollfixture.Complete(t, operation)
	if err := operation.RecordReceiptContext(t.Context(), 7); err != nil {
		t.Fatal(err)
	}
	admissionpollfixture.CompleteInspectionPollTestLifetime(t, operation, lifetimerecord.LifetimeTerminationCompleted)
	if err := operation.RecordWorkerSuccessContext(t.Context(), 7); err != nil {
		t.Fatal(err)
	}
	owner, err := ownerlease.Acquire(t.Context(), t, operation.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if releaseErr := owner.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	}()
	store.SetFaultInjector(&rejectInspectionLifetimeOwnerOpen{})
	defer store.SetFaultInjector(nil)

	facts, recorded, terminal, err := RecordedInspectionFacts(t.Context(), operation)
	if err != nil || !recorded || !terminal || string(facts) != "{\"eligible\":true}\n" {
		t.Fatalf("durable proof depended on lifetime recovery: facts=%s recorded=%t terminal=%t err=%v", facts, recorded, terminal, err)
	}
}

func TestManagedInspectionAdmissionRequiresLifetimeTermination(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	bound, _, _ := admissionruntimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	operation := admissionpollfixture.NewInspectionPollTestOperationAtWithOwnership(t, store, bound, time.Now().UTC(), taskmeta.RunnerOwnershipManaged)
	admissionpollfixture.Complete(t, operation)
	if err := operation.RecordReceiptContext(t.Context(), 7); err != nil {
		t.Fatal(err)
	}
	if err := operation.RecordWorkerSuccessContext(t.Context(), 7); err != nil {
		t.Fatal(err)
	}

	facts, recorded, terminal, err := RecordedInspectionFacts(t.Context(), operation)
	if facts != nil || recorded || terminal || err != nil {
		t.Fatalf("managed worker without empty-scope proof was admitted: facts=%s recorded=%t terminal=%t err=%v", facts, recorded, terminal, err)
	}
}

func TestRecordedInspectionFactsRejectsMissingManagedLifetimeRegistration(t *testing.T) {
	store, operation, _ := admissioncleanupfixture.NewCleanupInspectionTestOperationWithOwnership(
		t, inspectioncontract.ResultEligible, true, false, taskmeta.RunnerOwnershipManaged,
	)
	admissionpollfixture.CompleteInspectionPollTestLifetime(t, operation, lifetimerecord.LifetimeTerminationCompleted)
	registrationPath := filepath.Join(store.Root, "inspections", operation.Request().TaskID, "lifetime-registration.json")
	if err := os.Remove(registrationPath); err != nil {
		t.Fatal(err)
	}

	facts, recorded, terminal, err := RecordedInspectionFacts(t.Context(), operation)
	if facts != nil || recorded || terminal {
		t.Fatalf("missing managed lifetime registration changed the decision state: facts=%s recorded=%t terminal=%t", facts, recorded, terminal)
	}
	if !errors.Is(err, taskfault.ErrIdentityMismatch) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing managed lifetime registration error = %v, want identity mismatch and os.ErrNotExist", err)
	}
}

func TestFailedManagedWorkerProofDoesNotRunLifetimeRecovery(t *testing.T) {
	store, operation, job := admissioncleanupfixture.NewCleanupInspectionTestOperationWithOwnership(t, inspectioncontract.ResultUnavailable, false, false, taskmeta.RunnerOwnershipManaged)
	admissionpollfixture.CompleteInspectionPollTestLifetime(t, operation, lifetimerecord.LifetimeTerminationCompleted)
	if err := operation.RecordWorkerExitContext(t.Context(), job.ID, false); err != nil {
		t.Fatal(err)
	}
	owner, err := ownerlease.Acquire(t.Context(), t, operation.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if releaseErr := owner.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	}()
	store.SetFaultInjector(&rejectInspectionLifetimeOwnerOpen{})
	defer store.SetFaultInjector(nil)

	facts, recorded, terminal, err := RecordedInspectionFacts(t.Context(), operation)
	if facts != nil || !recorded || !terminal || !errors.Is(err, admissionfailure.ErrInspectionWorkerUnavailable) {
		t.Fatalf("failed proof depended on lifetime recovery: facts=%s recorded=%t terminal=%t err=%v", facts, recorded, terminal, err)
	}
}
