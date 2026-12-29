package observation

import (
	"context"
	"errors"
	"testing"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionqueue"
	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	admissionstagefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/stagefixture"
	admissionterminalfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/terminalfixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestPrivateInspectionPreparationWorksUnderExistingGenerationOwner(t *testing.T) {
	for _, exclusive := range []bool{false, true} {
		name := "shared-maintenance"
		if exclusive {
			name = "exclusive-migration"
		}
		t.Run(name, func(t *testing.T) { verifyPrivatePreparationGenerationOwner(t, exclusive) })
	}
}

func verifyPrivatePreparationGenerationOwner(t *testing.T, exclusive bool) {
	t.Helper()
	store, operation, job := admissioncleanupfixture.NewCleanupInspectionTestOperation(t, inspectioncontract.ResultUnavailable, false)
	if err := pueue.WithBootstrapLock(t.Context(), store.Root, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	prepare := func(owned context.Context) error {
		return admissionterminalfixture.NewCleanup().PrepareTerminalEvidence(owned, store.Root, operation.Request().Binding.Supervisor, []queuestatus.Job{job})
	}
	var err error
	if exclusive {
		err = pueue.WithBootstrapLockContext(ctx, store.Root, prepare)
	} else {
		err = pueue.WithSupervisorLeaseContext(ctx, store.Root, prepare)
	}
	if err != nil {
		t.Fatalf("preparation re-entered its generation owner: %v", err)
	}
	plan, err := admissionterminalfixture.NewCleanup().AuthorizeSuccessfulCleanup(ctx, store.Root, operation.Request().Binding.Supervisor, []queuestatus.Job{job})
	if err != nil || len(plan.RemoveIDs) != 1 || plan.RemoveIDs[0] != job.ID {
		t.Fatalf("prepared row did not authorize from durable evidence: %+v, %v", plan, err)
	}
	facts, awaitErr := Await(ctx, operation, nil, inspectionqueue.Submission{}, admissionstagefixture.DiscardStageCleanup)
	if facts != nil || !errors.Is(awaitErr, admissionfailure.ErrInspectionWorkerUnavailable) {
		t.Fatalf("admission lost terminal evidence after queue removal: %s, %v", facts, awaitErr)
	}
}
