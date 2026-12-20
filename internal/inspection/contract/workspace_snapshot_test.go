package contract

import (
	"strings"
	"testing"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	taskworkspace "github.com/hishamkaram/delegation-layer/internal/task/workspacebinding"
)

func TestInspectionRequestWorkspaceBindingIsAnIndependentSnapshot(t *testing.T) {
	original := taskspec.TaskRecord{Workspace: &taskworkspace.WorkspaceBinding{ID: strings.Repeat("a", 32), Reservation: 1, RequestSHA256: taskdigest.ComputeSHA256(nil), BudgetNanos: 1}}
	copy := CloneTaskRecord(original)
	copy.Workspace.Reservation++
	if original.Workspace.Reservation != 1 {
		t.Fatal("mutating a request snapshot changed its caller's workspace use")
	}
}
