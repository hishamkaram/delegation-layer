package acceptance

import (
	"errors"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionproof"
	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	admissionlifetimefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/lifetimefixture"
	admissionterminalfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/terminalfixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
)

func TestInspectionObservationCannotAdmitManagedSuccessWithoutLifetimeProof(t *testing.T) {
	_, operation, job := admissioncleanupfixture.NewCleanupInspectionTestOperationWithOwnership(t, inspectioncontract.ResultEligible, true, false, taskmeta.RunnerOwnershipManaged)
	admissionlifetimefixture.RecordInspectionLifetimeRegistration(t, operation, admissionlifetimefixture.InspectionRecoveryBootID(t), lifetimerecord.LifetimeAssuranceCooperative)
	identity := operation.Request().SupervisorIdentity()

	facts, ended, err := acceptInspectionObservation(t.Context(), operation, nil, &identity, job)
	if facts != nil || ended || err != nil {
		t.Fatalf("ended inspection acceptance = facts=%s ended=%t err=%v", facts, ended, err)
	}
	if _, succeeded, proofErr := operation.ReadWorkerResultContext(t.Context()); !errors.Is(proofErr, os.ErrNotExist) || succeeded {
		t.Fatalf("guardian row published exact worker success: succeeded=%t err=%v", succeeded, proofErr)
	}
}

func TestFailedManagedInspectionRefusesAfterGuardianLossBeforeTermination(t *testing.T) {
	store, operation, job := admissioncleanupfixture.NewCleanupInspectionTestOperationWithOwnership(t, inspectioncontract.ResultUnavailable, false, false, taskmeta.RunnerOwnershipManaged)
	admissionlifetimefixture.RecordInspectionLifetimeRegistration(t, operation, admissionlifetimefixture.InspectionRecoveryBootID(t), lifetimerecord.LifetimeAssuranceCooperative)
	identity := operation.Request().SupervisorIdentity()

	facts, ended, acceptErr := acceptInspectionObservation(t.Context(), operation, nil, &identity, job)
	if facts != nil || ended || acceptErr != nil {
		t.Fatalf("failed inspection acceptance after guardian loss = facts=%s ended=%t err=%v", facts, ended, acceptErr)
	}
	if _, _, resultErr := operation.ReadWorkerResultContext(t.Context()); !errors.Is(resultErr, os.ErrNotExist) {
		t.Fatalf("failed acceptance recorded worker exit before lifetime proof: %v", resultErr)
	}

	if err := operation.RecordWorkerExitContext(t.Context(), job.ID, false); err != nil {
		t.Fatal(err)
	}
	facts, recorded, terminal, replayErr := inspectionproof.RecordedInspectionFacts(t.Context(), operation)
	if facts != nil || recorded || terminal || replayErr != nil {
		t.Fatalf("queue failure replaced missing guardian Wait proof: facts=%s recorded=%t terminal=%t err=%v", facts, recorded, terminal, replayErr)
	}

	plan, cleanupErr := admissionterminalfixture.NewCleanup().AuthorizeSuccessfulCleanup(t.Context(), store.Root, operation.Request().Binding.Supervisor, []queuestatus.Job{job})
	if cleanupErr != nil || len(plan.RemoveIDs) != 0 || plan.Settling {
		t.Fatalf("failed inspection with unproven lifetime was authorized for cleanup: plan=%+v err=%v", plan, cleanupErr)
	}
	if _, err := operation.ReadLifetimeTerminationContext(t.Context()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("guardian-loss fixture acquired false termination proof: %v", err)
	}
}
