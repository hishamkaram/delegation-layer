package inspectionlifetime

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"

	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	admissionlifetimefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/lifetimefixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
)

func TestRecoverInspectionLifetimeHistoricalWithoutRegistration(t *testing.T) {
	_, operation, _ := admissioncleanupfixture.NewCleanupInspectionTestOperation(t, inspectioncontract.ResultUnavailable, false)

	if err := RecoverInspectionLifetime(t.Context(), operation); err != nil {
		t.Fatalf("historical inspection recovery = %v, want nil", err)
	}
}

func TestRecoverInspectionLifetimeCleansUnregisteredIntentWithoutTerminationEvidence(t *testing.T) {
	_, operation, _ := admissioncleanupfixture.NewCleanupInspectionTestOperation(t, inspectioncontract.ResultUnavailable, false)
	_, err := operation.RecordLifetimeIntentContext(t.Context(), lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "pg:" + strings.Repeat("b", 32),
		BootID:    admissionlifetimefixture.InspectionRecoveryBootID(t),
		Deadline:  operation.Deadline(),
	})
	if err != nil {
		t.Fatal(err)
	}

	if err = RecoverInspectionLifetime(t.Context(), operation); err != nil {
		t.Fatalf("recover unregistered intent: %v", err)
	}
	if _, err = operation.ReadLifetimeRegistrationContext(t.Context()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unregistered intent fabricated registration: %v", err)
	}
	if _, err = operation.ReadLifetimeTerminationContext(t.Context()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unregistered intent fabricated termination: %v", err)
	}
}

func TestSuccessfulInspectionLifetimeEvidenceRejectsIncompleteManagedState(t *testing.T) {
	_, operation, job := admissioncleanupfixture.NewCleanupInspectionTestOperation(t, inspectioncontract.ResultEligible, true)
	_, err := operation.RecordLifetimeIntentContext(t.Context(), lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "pg:" + strings.Repeat("d", 32),
		BootID:    admissionlifetimefixture.InspectionRecoveryBootID(t),
		Deadline:  operation.Deadline(),
	})
	if err != nil {
		t.Fatal(err)
	}

	ready, err := SuccessfulInspectionLifetimeEvidence(t.Context(), operation)
	if ready || err != nil {
		t.Fatalf("incomplete managed lifetime entered historical proof path: ready=%t err=%v", ready, err)
	}
	if err = ValidateInspectionLifetime(t.Context(), operation, operation.Request().TaskID, job); !errors.Is(err, grouprecord.ErrGroupMigrationBusy) {
		t.Fatalf("incomplete managed lifetime migration error=%v, want busy", err)
	}
}

func TestRecoverInspectionLifetimeBeforeWorkerAcknowledgementRefusesWithoutTerminalProof(t *testing.T) {
	_, operation, _ := admissioncleanupfixture.NewCleanupInspectionTestOperation(t, inspectioncontract.ResultUnavailable, false)
	bootID := admissionlifetimefixture.InspectionRecoveryBootID(t)
	plan := "pg:" + strings.Repeat("c", 32)
	if _, err := operation.RecordLifetimeIntentContext(t.Context(), lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: plan,
		BootID:    bootID,
		Deadline:  operation.Deadline(),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := operation.RecordLifetimeRegistrationContext(t.Context(), lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopeID:   plan,
		BootID:    bootID,
		Deadline:  operation.Deadline(),
	}); err != nil {
		t.Fatal(err)
	}

	if err := RecoverInspectionLifetime(t.Context(), operation); !errors.Is(err, scopeerr.ErrUnverifiableLaunch) {
		t.Fatalf("recover pre-ack registration = %v, want ErrUnverifiableLaunch", err)
	}
	if _, err := operation.ReadLifetimeTerminationContext(t.Context()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("pre-ack recovery wrote terminal evidence: %v", err)
	}
}

func TestRecoverInspectionLifetimeChangedBootRecordsRecovery(t *testing.T) {
	_, operation, _ := admissioncleanupfixture.NewCleanupInspectionTestOperation(t, inspectioncontract.ResultUnavailable, false)
	admissionlifetimefixture.RecordInspectionLifetimeRegistration(t, operation, admissionlifetimefixture.DifferentNativeBootID(t), lifetimerecord.LifetimeAssuranceCooperative)

	if err := RecoverInspectionLifetime(t.Context(), operation); err != nil {
		t.Fatalf("changed-boot inspection recovery = %v", err)
	}
	termination, err := operation.ReadLifetimeTerminationContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if termination.Cause != lifetimerecord.LifetimeTerminationPreviousBoot || !termination.ScopeEmpty {
		t.Fatalf("changed-boot termination = %+v", termination)
	}
}

func TestRecoverInspectionLifetimeRefusesCooperativeScopeWithoutLaunchIdentity(t *testing.T) {
	_, operation, _ := admissioncleanupfixture.NewCleanupInspectionTestOperation(t, inspectioncontract.ResultUnavailable, false)
	admissionlifetimefixture.RecordInspectionLifetimeRegistration(t, operation, admissionlifetimefixture.InspectionRecoveryBootID(t), lifetimerecord.LifetimeAssuranceCooperative)

	if err := RecoverInspectionLifetime(t.Context(), operation); !errors.Is(err, scopeerr.ErrUnverifiableLaunch) {
		t.Fatalf("zero-ref cooperative recovery = %v, want unverifiable launch", err)
	}
	if _, err := operation.ReadLifetimeTerminationContext(t.Context()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("zero-ref cooperative recovery wrote termination: %v", err)
	}
}

func TestRecoverInspectionLifetimeRecoversMissingWaitFromExactWorkerAbsence(t *testing.T) {
	_, operation, _ := admissioncleanupfixture.NewCleanupInspectionTestOperation(t, inspectioncontract.ResultUnavailable, false)
	admissionlifetimefixture.RecordInspectionLifetimeRegistration(t, operation, admissionlifetimefixture.InspectionRecoveryBootID(t), lifetimerecord.LifetimeAssuranceCooperative)
	owner, err := ownerlease.Acquire(t.Context(), t, operation.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	termination, err := operation.RecordLifetimeTerminationContext(t.Context(), lifetimerecord.LifetimeTerminationRecovery)
	releaseErr := owner.Release()
	if err != nil {
		t.Fatal(err)
	}
	if releaseErr != nil {
		t.Fatal(releaseErr)
	}

	if err = RecoverInspectionLifetime(t.Context(), operation); err != nil {
		t.Fatal(err)
	}
	completion, err := operation.ReadLifetimeWorkerWaitContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if completion.Result != lifetimerecord.LifetimeWorkerWaitAbsent || completion.AbsenceProof != lifetimerecord.LifetimeAbsenceExactWorker || completion.ExitCode != nil || lifetimerecord.LifetimeWorkerWaitIsQualified(completion) {
		t.Fatalf("absence was not a precise non-Wait completion: %+v", completion)
	}
	current, err := operation.ReadLifetimeTerminationContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if *current != *termination {
		t.Fatalf("existing termination changed: before=%+v after=%+v", termination, current)
	}
}
