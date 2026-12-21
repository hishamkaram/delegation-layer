package continuationworkspace

import (
	"strings"
	"testing"

	taskdispatchscope "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
	tasksuccessorworkspace "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/successorworkspace"
	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	taskworkspace "github.com/hishamkaram/delegation-layer/internal/task/workspacebinding"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	releasecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/release"
	resourcefixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/resource"
)

func OrdinaryContinuationDoesNotOpenWorkspaceStore(t *testing.T, options func() taskdispatchscope.DispatchOptions) {
	response, err := tasksuccessorworkspace.PrepareContinuationWorkspace("/nonexistent/state", options(), taskspec.TaskRecord{})
	if err != nil || response != nil {
		t.Fatalf("ordinary continuation touched optional workspace state: %+v, %v", response, err)
	}
}

func ManagedContinuationRejectsReleasedWorkspaceBeforeCwdAccess(t *testing.T, options func() taskdispatchscope.DispatchOptions) {
	store, resource := resourcefixture.NewResource(t)
	if err := resource.RecordRelease(t.Context(), releasecontract.ReleaseRecord{SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, OperationID: strings.Repeat("d", 32), Discard: true}); err != nil {
		t.Fatal(err)
	}
	predecessor := taskspec.TaskRecord{CanonicalCwd: "/removed/checkout", Workspace: &taskworkspace.WorkspaceBinding{ID: resource.Request().WorkspaceID}}
	response, err := tasksuccessorworkspace.PrepareContinuationWorkspace(store.Root, options(), predecessor)
	causeassert.Require(t, "released workspace", err, workspace.ErrReleased)
	if response == nil || response.State != "cleanup_pending" {
		t.Fatalf("released workspace fell through to provider/cwd preparation: %+v, %v", response, err)
	}
}

func ManagedContinuationDoesNotStealWorkspaceUseOwner(t *testing.T, options func() taskdispatchscope.DispatchOptions) {
	store, resource := resourcefixture.NewResource(t)
	owner, err := resource.AcquireUseOwner(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if releaseErr := owner.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	})
	predecessor := taskspec.TaskRecord{Workspace: &taskworkspace.WorkspaceBinding{ID: resource.Request().WorkspaceID}}
	_, err = tasksuccessorworkspace.PrepareContinuationWorkspace(store.Root, options(), predecessor)
	causeassert.Require(t, "active workspace owner", err, workspace.ErrBusy)
}
