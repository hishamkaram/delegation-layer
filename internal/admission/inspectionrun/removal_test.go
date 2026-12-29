package inspectionrun

import (
	"context"
	"errors"
	"os"
	"testing"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionqueue"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionrun/internal/observation"
	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	admissionpollfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/pollfixture"
	admissionstagefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/stagefixture"
	admissionterminalfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/terminalfixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestPrivateSuccessfulCleanupPreservesInspectionExitBeforeRemoval(t *testing.T) {
	for _, tc := range []struct {
		name      string
		reason    inspectioncontract.ResultReason
		succeeded bool
		wantErr   error
	}{
		{name: "eligible result and successful worker", reason: inspectioncontract.ResultEligible, succeeded: true},
		{name: "eligible result but failed worker", reason: inspectioncontract.ResultEligible, wantErr: admissionfailure.ErrInspectionWorkerUnavailable},
		{name: "failed local inspection and worker", reason: inspectioncontract.ResultUnavailable, wantErr: admissionfailure.ErrInspectionWorkerUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertCleanupInspectionExitSaved(t, tc.reason, tc.succeeded, tc.wantErr)
		})
	}
}

func assertCleanupInspectionExitSaved(t *testing.T, reason inspectioncontract.ResultReason, wantSucceeded bool, wantErr error) {
	t.Helper()
	store, operation, job := admissioncleanupfixture.NewCleanupInspectionTestOperation(t, reason, wantSucceeded)
	if wantSucceeded {
		admissionpollfixture.CompleteInspectionPollTestLifetime(t, operation, lifetimerecord.LifetimeTerminationCompleted)
	}
	request := operation.Request()
	if _, _, proofErr := operation.ReadWorkerResultContext(t.Context()); !errors.Is(proofErr, os.ErrNotExist) {
		t.Fatalf("fixture already has independent worker observation: %v", proofErr)
	}
	if err := admissionterminalfixture.NewCleanup().PrepareTerminalEvidence(t.Context(), store.Root, request.Binding.Supervisor, []queuestatus.Job{job}); err != nil {
		t.Fatal(err)
	}
	plan, cleanupErr := admissionterminalfixture.NewCleanup().AuthorizeSuccessfulCleanup(t.Context(), store.Root, request.Binding.Supervisor, []queuestatus.Job{job})
	if cleanupErr != nil || len(plan.RemoveIDs) != 1 || plan.RemoveIDs[0] != job.ID || plan.Settling {
		t.Fatalf("cleanup did not authorize its completed inspection row: plan=%+v want=[%d] err=%v", plan, job.ID, cleanupErr)
	}
	result, succeeded, resultErr := operation.ReadWorkerResultContext(t.Context())
	if resultErr != nil || result.Reason != reason || succeeded != wantSucceeded {
		t.Fatalf("cleanup selected row before saving its exact worker result: result=%+v succeeded=%t err=%v", result, succeeded, resultErr)
	}
	admissioncleanupfixture.AssertCleanupInspectionTestProof(t, operation, wantSucceeded)

	// Once cleanup authorizes removal, admission must no longer need the queue
	// row. A nil supervisor makes any queue fallback invalid.
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	facts, awaitErr := observation.Await(ctx, operation, nil, inspectionqueue.Submission{}, admissionstagefixture.DiscardStageCleanup)
	if !errors.Is(awaitErr, wantErr) {
		t.Fatalf("admission did not finish from the saved worker result: facts=%s err=%v wantErr=%v", facts, awaitErr, wantErr)
	}
	wantFacts := ""
	if wantSucceeded {
		wantFacts = "{\"eligible\":true}\n"
	}
	if string(facts) != wantFacts {
		t.Fatalf("saved worker result changed admission facts: got=%s want=%s", facts, wantFacts)
	}
}
