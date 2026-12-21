package manageduse

import (
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskworkspace "github.com/hishamkaram/delegation-layer/internal/task/workspacebinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	workspacetaskuse "github.com/hishamkaram/delegation-layer/internal/workspaces/taskuse"
)

type Use struct {
	Task        *taskdir.TaskDir
	Reservation usecontract.Reservation
	Subject     usecontract.Subject
}

func Seed(t *testing.T, store *taskdir.Store, template *taskdir.TaskDir, resource *workspaceresource.Resource, taskID string) Use {
	t.Helper()
	request, metadata, err := template.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	digest := taskdigest.ComputeSHA256([]byte("admission " + taskID))
	reservation, err := resource.Reserve(t.Context(), usecontract.Subject{Kind: usecontract.SubjectAdmission, ID: taskID, SHA256: digest})
	if err != nil {
		t.Fatal(err)
	}
	clonedRequest, clonedMetadata := *request, *metadata
	clonedRequest.TaskID, clonedMetadata.TaskID = taskID, taskID
	clonedRequest.Workspace = &taskworkspace.WorkspaceBinding{ID: resource.Request().WorkspaceID, Reservation: reservation.Sequence, RequestSHA256: digest, BudgetNanos: int64(time.Minute)}
	subject, err := workspacetaskuse.TaskSubject(clonedRequest)
	if err != nil {
		t.Fatal(err)
	}
	if err = resource.RecordCaptureObligationWithBudget(t.Context(), reservation, subject, int64(time.Minute)); err != nil {
		t.Fatal(err)
	}
	td, err := store.CreateTask(taskID, &clonedRequest, []byte("brief"), &clonedMetadata)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return Use{Task: td, Reservation: reservation, Subject: subject}
}

func Seal(t *testing.T, resource *workspaceresource.Resource, use Use, captureID string) {
	t.Helper()
	candidate := capturecontract.CaptureCandidate{
		SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, OperationID: captureID, Subject: use.Subject,
		BaseOID: strings.Repeat("a", 40), ObservedHEAD: strings.Repeat("b", 40), TreeOID: strings.Repeat("c", 40),
		SnapshotRef: "refs/delegate/capture-" + captureID, ObjectFormat: "sha1",
	}
	if err := resource.RecordCaptureCandidate(t.Context(), candidate); err != nil {
		t.Fatal(err)
	}
	receipt := capturecontract.CaptureReceipt{
		SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, OperationID: captureID, Subject: use.Subject,
		Status: "captured", Candidate: &candidate, TerminationSHA256: taskdigest.ComputeSHA256([]byte("termination")), WorkerWaitSHA256: taskdigest.ComputeSHA256([]byte("wait")),
	}
	if err := resource.RecordCaptureReceipt(t.Context(), receipt); err != nil {
		t.Fatal(err)
	}
	if err := resource.CloseReservation(t.Context(), use.Reservation, "captured", captureID); err != nil {
		t.Fatal(err)
	}
}
