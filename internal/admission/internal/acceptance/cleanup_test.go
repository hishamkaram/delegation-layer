package acceptance

import (
	"errors"
	"os"
	"testing"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	admissionpollfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/pollfixture"
	admissionterminalfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/terminalfixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
)

func TestTerminalInspectionDecisionDoesNotOwnQueueCleanup(t *testing.T) {
	for _, tc := range []struct {
		name      string
		reason    inspectioncontract.ResultReason
		succeeded bool
		wantErr   error
	}{
		{name: "eligible success", reason: inspectioncontract.ResultEligible, succeeded: true},
		{name: "unavailable failure", reason: inspectioncontract.ResultUnavailable, wantErr: admissionfailure.ErrInspectionWorkerUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertTerminalInspectionDecisionOnly(t, tc.reason, tc.succeeded, tc.wantErr)
		})
	}
}

func assertTerminalInspectionDecisionOnly(t *testing.T, reason inspectioncontract.ResultReason, succeeded bool, wantErr error) {
	t.Helper()
	store := supervisorfixtureinspection.NewInspectionStore(t)
	supervisor, removals, statusQueries := admissionterminalfixture.NewCleanupSupervisor(t, store)
	operation, job := admissioncleanupfixture.NewTerminalInspectionCleanupOperation(t, store, supervisor, reason, succeeded)
	if succeeded {
		admissionpollfixture.CompleteInspectionPollTestLifetime(t, operation, lifetimerecord.LifetimeTerminationCompleted)
	}
	identity := operation.Request().SupervisorIdentity()

	facts, ended, acceptErr := acceptInspectionObservation(t.Context(), operation, supervisor, &identity, job)
	if !ended || !errors.Is(acceptErr, wantErr) {
		t.Fatalf("terminal inspection acceptance = facts=%s ended=%t err=%v, want err=%v", facts, ended, acceptErr, wantErr)
	}
	if succeeded && string(facts) != "{\"eligible\":true}\n" {
		t.Fatalf("successful inspection facts = %s", facts)
	}
	if !succeeded && facts != nil {
		t.Fatalf("failed inspection returned facts: %s", facts)
	}
	if closeErr := supervisor.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if _, err := os.Lstat(removals); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("terminal inspection admission mutated its supervisor row: %v", err)
	}
	if _, err := os.Lstat(statusQueries); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("terminal inspection admission started a cleanup observation: %v", err)
	}
	result, gotSucceeded, resultErr := operation.ReadWorkerResultContext(t.Context())
	if resultErr != nil || gotSucceeded != succeeded || result.Reason != reason {
		t.Fatalf("cleanup did not preserve terminal inspection evidence: result=%+v succeeded=%t err=%v", result, gotSucceeded, resultErr)
	}
}
