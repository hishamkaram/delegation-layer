package capture_test

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
	wresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/journalfixture"
)

func TestUnlaunchedCaptureReceiptHasDistinctProofVariant(t *testing.T) {
	_, resource, _ := journalfixture.Open(t, wresource.EstablishResource)
	defer journalfixture.Close(t, resource)
	receipt := capturecontract.CaptureReceipt{SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, OperationID: journaltest.ID('e'), Subject: usecontract.Subject{Kind: usecontract.SubjectTask, ID: journaltest.ID('f'), SHA256: journaltest.SHA('a')}, Status: "unavailable", ReasonCode: "capture_not_launched", UnlaunchedSHA256: journaltest.SHA('b')}
	if err := resource.RecordCaptureReceipt(t.Context(), receipt); err != nil {
		t.Fatal(err)
	}
	stored, err := resource.CaptureReceipt(t.Context(), receipt.OperationID)
	if err != nil || stored.UnlaunchedSHA256 != receipt.UnlaunchedSHA256 || stored.TerminationSHA256 != "" || stored.WorkerWaitSHA256 != "" {
		t.Fatalf("unlaunched proof was replaced by native termination: %+v, %v", stored, err)
	}
	receipt.OperationID = journaltest.ID('c')
	receipt.TerminationSHA256 = journaltest.SHA('d')
	if err = resource.RecordCaptureReceipt(t.Context(), receipt); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("mixed native and unlaunched proof accepted: %v", err)
	}
}
