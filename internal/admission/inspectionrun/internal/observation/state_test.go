package observation

import (
	"errors"
	"os"
	"testing"

	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	admissionpollfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/pollfixture"
	admissionterminalfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/terminalfixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
)

func TestGuardianTerminalInspectionDecisionDoesNotOwnQueueCleanup(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	supervisor, removals, _ := admissionterminalfixture.NewCleanupSupervisor(t, store)
	operation, job := admissioncleanupfixture.NewTerminalInspectionCleanupOperation(t, store, supervisor, inspectioncontract.ResultEligible, true)
	admissionpollfixture.CompleteInspectionPollTestLifetime(t, operation, lifetimerecord.LifetimeTerminationCompleted)
	if err := operation.RecordWorkerSuccessContext(t.Context(), job.ID); err != nil {
		t.Fatal(err)
	}
	state := inspectionAwaitState{identity: operation.Request().SupervisorIdentity()}

	facts, ended, acceptErr := state.observe(t.Context(), operation, supervisor)
	if !ended || acceptErr != nil || string(facts) != "{\"eligible\":true}\n" {
		t.Fatalf("guardian-terminal inspection acceptance = facts=%s ended=%t err=%v", facts, ended, acceptErr)
	}
	if closeErr := supervisor.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if _, err := os.Lstat(removals); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("guardian-terminal admission mutated its supervisor row: %v", err)
	}
}
