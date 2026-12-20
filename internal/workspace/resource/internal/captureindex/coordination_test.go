package captureindex_test

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
	wresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/gitfixture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/journalfixture"
	obligationrecord "github.com/hishamkaram/delegation-layer/internal/workspace/resource/obligation"
)

func TestCaptureIDsIgnoresPurposeAndObligationRecords(t *testing.T) {
	_, resource, _ := journalfixture.Open(t, wresource.EstablishResource)
	defer journalfixture.Close(t, resource)

	source := gitfixture.Source(t)
	if err := resource.RecordSource(t.Context(), source); err != nil {
		t.Fatal(err)
	}
	subject := usecontract.Subject{Kind: usecontract.SubjectTask, ID: journaltest.ID('d'), SHA256: journaltest.SHA('e')}
	reservation, err := resource.Reserve(t.Context(), subject)
	if err != nil {
		t.Fatal(err)
	}
	if err = resource.RecordCaptureObligation(t.Context(), reservation, subject); err != nil {
		t.Fatal(err)
	}
	operationID := journaltest.ID('f')
	operation := contract.OperationRequest{
		SchemaVersion: task.SchemaVersion,
		OperationID:   operationID,
		WorkspaceID:   resource.Request().WorkspaceID,
		Kind:          contract.OperationCapture,
	}
	if _, err = resource.AssociateOperation(t.Context(), obligationrecord.CapturePurpose(reservation.Sequence), operation); err != nil {
		t.Fatal(err)
	}
	candidate := capturecontract.CaptureCandidate{
		SchemaVersion: task.SchemaVersion,
		WorkspaceID:   resource.Request().WorkspaceID,
		OperationID:   operationID,
		Subject:       subject,
		BaseOID:       source.BaseOID,
		ObservedHEAD:  strings.Repeat("b", 40),
		TreeOID:       strings.Repeat("c", 40),
		SnapshotRef:   "refs/delegate/capture-" + operationID,
		ObjectFormat:  source.ObjectFormat,
	}
	if err = resource.RecordCaptureCandidate(t.Context(), candidate); err != nil {
		t.Fatal(err)
	}
	receipt := capturecontract.CaptureReceipt{
		SchemaVersion:     task.SchemaVersion,
		WorkspaceID:       resource.Request().WorkspaceID,
		OperationID:       operationID,
		Subject:           subject,
		Status:            "captured",
		Candidate:         &candidate,
		TerminationSHA256: journaltest.SHA('g'),
		WorkerWaitSHA256:  journaltest.SHA('h'),
	}
	if err = resource.RecordCaptureReceipt(t.Context(), receipt); err != nil {
		t.Fatal(err)
	}
	if obligationrecord.CapturePurpose(reservation.Sequence) == obligationrecord.Name(reservation.Sequence) {
		t.Fatal("capture purpose and obligation share a record name")
	}

	ids, err := resource.CaptureIDs(t.Context())
	if err != nil {
		t.Fatalf("capture inventory failed with purpose and obligation records: %v", err)
	}
	if len(ids) != 1 || ids[0] != operationID {
		t.Fatalf("capture ids=%v, want [%s]", ids, operationID)
	}
}
