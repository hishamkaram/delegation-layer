package lineage

import (
	"os"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	taskworkspace "github.com/hishamkaram/delegation-layer/internal/task/workspacebinding"
	artifactcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/artifact"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	obligationrecord "github.com/hishamkaram/delegation-layer/internal/workspace/resource/obligation"
	workspacetaskuse "github.com/hishamkaram/delegation-layer/internal/workspaces/taskuse"
)

type Turn struct {
	Request     taskspec.TaskRecord
	Reservation usecontract.Reservation
	Subject     usecontract.Subject
}

func (l Repository) BeginTurn(t *testing.T, resource *workspaceresource.Resource, registration registrationcontract.Registration) Turn {
	t.Helper()
	taskID, err := randomid.NewTaskID()
	if err != nil {
		t.Fatal(err)
	}
	digest := taskdigest.ComputeSHA256([]byte("turn " + taskID))
	reservation, err := resource.Reserve(l.Scope.Context, usecontract.Subject{Kind: usecontract.SubjectAdmission, ID: taskID, SHA256: digest})
	if err != nil {
		t.Fatal(err)
	}
	request := taskspec.TaskRecord{
		SchemaVersion: task.SchemaVersion, RootID: l.Store.RootID, TaskID: taskID, Provider: "fixture", Mode: "read-only",
		CanonicalCwd: registration.CanonicalCwd, BudgetNanos: int64(time.Minute), BriefSHA256: digest,
		Workspace: &taskworkspace.WorkspaceBinding{ID: resource.Request().WorkspaceID, Reservation: reservation.Sequence, RequestSHA256: digest, BudgetNanos: int64(time.Minute)},
	}
	subject, err := workspacetaskuse.TaskSubject(request)
	if err != nil {
		t.Fatal(err)
	}
	if err = resource.RecordCaptureObligationWithBudget(l.Scope.Context, reservation, subject, int64(time.Minute)); err != nil {
		t.Fatal(err)
	}
	return Turn{Request: request, Reservation: reservation, Subject: subject}
}

func (l Repository) Baseline(t *testing.T, resource *workspaceresource.Resource, turn Turn) capturecontract.TurnBaseline {
	t.Helper()
	if err := l.ObserveBaseline(turn.Request, os.Environ()); err != nil {
		t.Fatalf("prelaunch baseline: %v", err)
	}
	baseline, err := resource.TurnBaseline(l.Scope.Context, turn.Reservation.Sequence)
	if err != nil {
		t.Fatal(err)
	}
	return baseline
}

// Capture is one recorded turn candidate with the artifacts its capture
// produced.
type Capture struct {
	capturecontract.CaptureCandidate
	artifacts []artifactcontract.Artifact
	operation *workspaceoperation.Operation
}

func (l Repository) CaptureTurn(t *testing.T, resource *workspaceresource.Resource, turn Turn) Capture {
	t.Helper()
	operation := l.CaptureOperation(t, resource, turn.Subject)
	if _, err := resource.AssociateOperation(l.Scope.Context, obligationrecord.CapturePurpose(turn.Reservation.Sequence), operation.Request()); err != nil {
		t.Fatal(err)
	}
	result, err := l.RunOperation(operation, os.Environ())
	if err != nil {
		t.Fatalf("turn capture: %v", err)
	}
	candidate, err := resource.CaptureCandidate(l.Scope.Context, operation.Request().OperationID)
	if err != nil || candidate.Turn == nil {
		t.Fatalf("turn capture candidate = %+v, %v", candidate, err)
	}
	return Capture{CaptureCandidate: candidate, artifacts: result.Artifacts, operation: operation}
}

func (l Repository) SealTurn(t *testing.T, resource *workspaceresource.Resource, turn Turn, capture Capture) {
	t.Helper()
	candidate := capture.CaptureCandidate
	receipt := capturecontract.CaptureReceipt{
		SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, OperationID: candidate.OperationID, Subject: turn.Subject,
		Status: "captured", Candidate: &candidate, Artifacts: capture.artifacts,
		TerminationSHA256: taskdigest.ComputeSHA256([]byte("termination")), WorkerWaitSHA256: taskdigest.ComputeSHA256([]byte("wait")),
	}
	if err := resource.RecordCaptureReceipt(l.Scope.Context, receipt); err != nil {
		t.Fatal(err)
	}
	if err := resource.CloseReservation(l.Scope.Context, turn.Reservation, "captured", candidate.OperationID); err != nil {
		t.Fatal(err)
	}
}

func AssertTurn(t *testing.T, turn *capturecontract.TurnObservation, content, head, index string) {
	t.Helper()
	if turn == nil || turn.Status != capturecontract.TurnObserved || turn.Content != content || turn.HEAD != head || turn.Index != index {
		t.Fatalf("turn observation = %+v, want content=%s head=%s index=%s", turn, content, head, index)
	}
}
