package capturescenario

import (
	"os"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/workspacecase"
	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"
	workspacecapture "github.com/hishamkaram/delegation-layer/internal/workspaces/capture"
	workspacetaskuse "github.com/hishamkaram/delegation-layer/internal/workspaces/taskuse"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	taskworkspace "github.com/hishamkaram/delegation-layer/internal/task/workspacebinding"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	resourcefixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/resource"
)

func WorkspaceReservationClosureBeforeTaskCreationDoesNotAwaitOutcome(t *testing.T, bind workspacecase.Bind) {
	store, resource := resourcefixture.NewResource(t)
	subject := usecontract.Subject{Kind: usecontract.SubjectAdmission, ID: resource.Request().TaskID, SHA256: resource.Request().RequestSHA256}
	reservation, err := resource.Reserve(t.Context(), subject)
	if err != nil {
		t.Fatal(err)
	}
	request := taskspec.TaskRecord{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID, TaskID: subject.ID,
		Workspace: &taskworkspace.WorkspaceBinding{ID: resource.Request().WorkspaceID, Reservation: reservation.Sequence, RequestSHA256: subject.SHA256, BudgetNanos: int64(time.Minute)},
	}
	if err = workspacetaskuse.RecordTaskCapture(store, request); err != nil {
		t.Fatal(err)
	}
	if err = workspacecapture.ReconcileUse(t.Context(), store, resource, bind(workspacecase.Inputs{})); err != nil {
		t.Fatalf("pre-task admission waited for nonexistent outcome: %v", err)
	}
	closed, err := resource.ReservationClosed(t.Context(), reservation.Sequence)
	if err != nil || closed.Disposition != "aborted-not-launched" {
		t.Fatalf("admission closure lost its not-launched disposition: %+v, %v", closed, err)
	}
	td, openErr := store.OpenTask(subject.ID)
	if td != nil {
		t.Cleanup(func() {
			if closeErr := td.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		})
	}
	causeassert.Require(t, "unexpected provider task after recovery", openErr, os.ErrNotExist)
	retried, err := resource.Reserve(t.Context(), subject)
	if err != nil || retried.Sequence != reservation.Sequence+1 {
		t.Fatalf("explicit retry did not receive a fresh admission reservation: %+v %v", retried, err)
	}
	previous, err := resource.ReservationClosed(t.Context(), reservation.Sequence)
	if err != nil || previous != closed {
		t.Fatalf("retry changed original admission closure: %+v %v", previous, err)
	}
}
