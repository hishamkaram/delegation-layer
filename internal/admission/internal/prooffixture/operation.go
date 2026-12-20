package prooffixture

import (
	"os"
	"path/filepath"
	"testing"

	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	admissionpollfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/pollfixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// incompleteInspection returns a journal whose result is visible and whose
// completion is not: reading it verifies the result, meets the missing
// completion and then proves the result, so a failed proof joins the
// absence with uncertain durability.
func Incomplete(t *testing.T) (*taskdir.Store, *inspectionop.Operation, queuestatus.Job) {
	t.Helper()
	store, operation, job := admissioncleanupfixture.NewCleanupInspectionTestOperation(t, inspectioncontract.ResultEligible, true)
	if err := os.Remove(filepath.Join(store.Root, "inspections", operation.Request().TaskID, "completion.json")); err != nil {
		t.Fatal(err)
	}
	return store, operation, job
}

// completedManagedInspection is an eligible managed inspection whose result,
// lifetime termination and worker success are all recorded.
func Completed(t *testing.T) (*taskdir.Store, *inspectionop.Operation) {
	t.Helper()
	store, operation, job := admissioncleanupfixture.NewCleanupInspectionTestOperationWithOwnership(t, inspectioncontract.ResultEligible, true, false, taskmeta.RunnerOwnershipManaged)
	admissionpollfixture.CompleteInspectionPollTestLifetime(t, operation, lifetimerecord.LifetimeTerminationCompleted)
	if err := operation.RecordWorkerSuccessContext(t.Context(), job.ID); err != nil {
		t.Fatal(err)
	}
	return store, operation
}
