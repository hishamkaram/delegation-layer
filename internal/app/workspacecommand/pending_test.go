package workspacecommand_test

import (
	"context"
	"errors"
	"testing"
	"time"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	"github.com/hishamkaram/delegation-layer/internal/app/workspacecommand"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"

	workspacedescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"
	workspacesubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	resourcefixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/resource"
)

func TestWorkspaceResponseViewDeadlineDoesNotFailPendingOperation(t *testing.T) {
	store, resource := resourcefixture.NewResource(t)
	control, err := store.OpenWorkspace(t.Context(), resource.Request().WorkspaceID, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := control.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	held, release, finished := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		finished <- control.WithLock(t.Context(), func(*taskdir.ControlTransaction) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	result := commandcapture.Of(workspacecommand.Response(t.Context(), store, resource, "", controlresponse.New("workspace"), workspace.ErrPending))
	close(release)
	if err = <-finished; err != nil {
		t.Fatal(err)
	}
	if result.Code != 3 || result.Response.Workspace.State != "undetermined" || result.Response.Workspace.NextAction != "watch_workspace" || result.Response.Workspace.Capture != nil {
		t.Fatalf("view timeout fabricated an operation failure or readable state: %+v", result)
	}
}

func TestWorkspaceResponseDoesNotHideFaultsJoinedWithViewDeadline(t *testing.T) {
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	for _, faults := range [][2]error{{workspace.ErrPending, errors.Join(context.DeadlineExceeded, task.ErrEvidenceFault)}, {taskfault.ErrIdentityMismatch, context.DeadlineExceeded}} {
		response := controlresponse.New("workspace")
		response.Workspace = &workspacedescription.Description{ID: "fixture-workspace"}
		result := commandcapture.Of(workspacecommand.FinishResponse(ctx, response, faults[0], faults[1]))
		if result.Code != 1 {
			t.Fatalf("view deadline hid a concrete fault: %+v", result)
		}
	}
}

func TestWorkspaceControlUncertaintyKeepsObservationPending(t *testing.T) {
	store, resource := resourcefixture.NewResource(t)
	for _, cause := range []error{queueprotocol.ErrInFlight, pueue.ErrSubmissionUncertain, pueue.ErrEnqueueUncertain} {
		err := workspacesubmission.ControlError(cause)
		if !errors.Is(err, workspace.ErrPending) || !errors.Is(err, cause) {
			t.Fatalf("control uncertainty lost its cause: %v", err)
		}
		result := commandcapture.Of(workspacecommand.Response(t.Context(), store, resource, "", controlresponse.New("workspace"), err))
		if result.Code != 3 || result.Response.Workspace.NextAction != "watch_workspace" {
			t.Fatalf("control uncertainty became a failed or successful operation: %+v", result)
		}
	}
	result := commandcapture.Of(workspacecommand.Response(t.Context(), store, resource, "", controlresponse.New("workspace"), workspacesubmission.ControlError(task.ErrEvidenceFault)))
	if result.Code != 1 {
		t.Fatalf("evidence fault was classified as pending: %+v", result)
	}
}

func TestWorkspacePendingActionDoesNotHideJoinedFault(t *testing.T) {
	for _, pending := range []error{workspace.ErrBusy, workspace.ErrPending} {
		response := controlresponse.New("workspace")
		response.Workspace = &workspacedescription.Description{ID: "fixture-workspace"}
		result := commandcapture.Of(workspacecommand.FinishResponse(t.Context(), response, errors.Join(pending, task.ErrEvidenceFault), nil))
		if result.Code != 1 || !errors.Is(result.Err, task.ErrEvidenceFault) {
			t.Fatalf("pending classification hid an evidence fault: %+v", result)
		}
	}
}
