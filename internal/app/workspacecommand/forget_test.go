package workspacecommand_test

import (
	"testing"
	"time"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/workspacecommand"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	workspaceacknowledgement "github.com/hishamkaram/delegation-layer/internal/workspaces/acknowledgement"
	workspaceforget "github.com/hishamkaram/delegation-layer/internal/workspaces/forget"
	resourcefixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/resource"
)

func TestWorkspaceForgetIntentKeepsFirstBudgetAndDeadline(t *testing.T) {
	store, resource := resourcefixture.NewFinalizeFixture(t)
	intent, err := workspaceforget.EnsureForgetIntent(t.Context(), store, resource, 17*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := workspaceforget.EnsureForgetIntent(t.Context(), store, resource, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if replayed.OperationID != intent.OperationID || replayed.BudgetNanos != int64(17*time.Second) || replayed.Deadline != intent.Deadline {
		t.Fatalf("replay renewed original forget authorization: initial=%+v replay=%+v", intent, replayed)
	}
	observed, code, err := workspacecommand.ActionResponse(t.Context(), store, resource, "forget", false, workspaceacknowledgement.ActionAcknowledgement{}, controlresponse.New("workspace"), workspace.ErrPending)
	if code != 3 || err != nil || observed.Workspace.NextAction != "watch_workspace" || observed.Workspace.OperationID != "" {
		t.Fatalf("helperless forget intent was treated as an unaccepted action: %+v (exit %d, err %v)", observed, code, err)
	}
}
