package taskuse_test

import (
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	taskworkspace "github.com/hishamkaram/delegation-layer/internal/task/workspacebinding"
	workspacetaskuse "github.com/hishamkaram/delegation-layer/internal/workspaces/taskuse"

	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	resourcefixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/resource"
)

func TestSeededRecordManagedTaskCapturePreservesWorkspaceBudget(t *testing.T) {
	store, resource := resourcefixture.NewFinalizeFixture(t)
	taskID := resource.Request().TaskID
	requestSHA := taskdigest.ComputeSHA256([]byte("admission request"))
	reservation, err := resource.Reserve(t.Context(), usecontract.Subject{Kind: usecontract.SubjectAdmission, ID: taskID, SHA256: requestSHA})
	if err != nil {
		t.Fatal(err)
	}
	request := taskspec.TaskRecord{SchemaVersion: task.SchemaVersion, RootID: resource.Request().RootID, TaskID: taskID, Workspace: &taskworkspace.WorkspaceBinding{
		ID: resource.Request().WorkspaceID, Reservation: reservation.Sequence, RequestSHA256: requestSHA, BudgetNanos: int64(31 * time.Second),
	}}
	err = workspacetaskuse.RecordTaskCapture(store, request)
	if err != nil {
		t.Fatal(err)
	}
	obligation, err := resource.CaptureObligation(t.Context(), reservation.Sequence)
	if err != nil {
		t.Fatal(err)
	}
	if obligation.BudgetNanos != request.Workspace.BudgetNanos {
		t.Fatalf("capture budget=%d, want %d", obligation.BudgetNanos, request.Workspace.BudgetNanos)
	}
}
