package capturefixture

import (
	"context"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"
	artifactcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/artifact"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	gitrepocontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
)

type journal interface {
	Request() registrationcontract.ResourceRequest
	RecordCaptureCandidate(context.Context, capturecontract.CaptureCandidate) error
	RecordCaptureReceipt(context.Context, capturecontract.CaptureReceipt) error
	CaptureReceipt(context.Context, string) (capturecontract.CaptureReceipt, error)
	CaptureIDs(context.Context) ([]string, error)
}

func Record(t *testing.T, resource journal, source gitrepocontract.Source) {
	t.Helper()
	operationID := journaltest.ID('w')
	subject := usecontract.Subject{Kind: usecontract.SubjectTask, ID: journaltest.ID('x'), SHA256: journaltest.SHA('y')}
	candidate := Candidate(resource.Request().WorkspaceID, source, subject, operationID)
	if err := resource.RecordCaptureCandidate(t.Context(), candidate); err != nil {
		t.Fatal(err)
	}
	receipt := capturecontract.CaptureReceipt{
		SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, OperationID: operationID,
		Subject: subject, Status: "captured", Candidate: &candidate,
		Artifacts:         []artifactcontract.Artifact{{Name: "patch", Length: 5, SHA256: taskdigest.ComputeSHA256([]byte("patch"))}},
		TerminationSHA256: journaltest.SHA('z'), WorkerWaitSHA256: journaltest.SHA('a'),
	}
	if err := resource.RecordCaptureReceipt(t.Context(), receipt); err != nil {
		t.Fatal(err)
	}
	if got, err := resource.CaptureReceipt(t.Context(), operationID); err != nil || got.OperationID != operationID {
		t.Fatalf("receipt=%+v err=%v", got, err)
	}
	ids, err := resource.CaptureIDs(t.Context())
	if err != nil || !slices.Equal(ids, []string{operationID}) {
		t.Fatalf("capture ids=%v err=%v", ids, err)
	}
	badReceipt := receipt
	badReceipt.ReasonCode = "different"
	err = resource.RecordCaptureReceipt(t.Context(), badReceipt)
	causeassert.Require(t, "conflicting capture receipt", err, task.ErrEvidenceFault)
}
