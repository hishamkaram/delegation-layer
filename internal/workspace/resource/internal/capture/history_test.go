package capture_test

import (
	"errors"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
	wresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/capturefixture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/checkpointfixture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/gitfixture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/journalfixture"
)

// TestHistoricalCaptureClosuresStayAcceptedWhileCheckpointSuccessIsNative
// pairs each historical capture closure that remains accepted with the
// refusal of the same closure for a new checkpoint success.
func TestHistoricalCaptureClosuresStayAcceptedWhileCheckpointSuccessIsNative(t *testing.T) {
	_, resource, _ := journalfixture.Open(t, wresource.EstablishResource)
	defer journalfixture.Close(t, resource)
	source := gitfixture.Source(t)
	gitfixture.RecordSource(t, resource, source)
	store := journaltest.NewCheckpointStore(t)
	operation := checkpointfixture.Open(t, store, journaltest.OrdinaryCheckpointRequest(store, journaltest.ID('1'), time.Now().Add(time.Hour)))
	candidate := journaltest.CheckpointCandidate(t, operation)
	if err := operation.RecordCheckpointCandidate(t.Context(), candidate); err != nil {
		t.Fatal(err)
	}
	digest := journaltest.SHA('5')
	historical := []struct {
		name    string
		closure func(*capturecontract.CaptureReceipt)
	}{
		{name: "previous boot", closure: journaltest.PreviousBootCaptureClosure(digest)},
		{name: "native", closure: journaltest.NativeCaptureClosure(digest, digest)},
	}
	for index, row := range historical {
		operationID := journaltest.ID(byte('a' + index))
		capture := capturefixture.Candidate(resource.Request().WorkspaceID, source, journaltest.SubjectFor('c'), operationID)
		if err := resource.RecordCaptureCandidate(t.Context(), capture); err != nil {
			t.Fatal(err)
		}
		captured := capturecontract.CaptureReceipt{SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, OperationID: operationID, Subject: capture.Subject, Status: "captured", Candidate: &capture}
		row.closure(&captured)
		if err := resource.RecordCaptureReceipt(t.Context(), captured); err != nil {
			t.Fatalf("%s: historical capture refused: %v", row.name, err)
		}
	}
	refused := map[string]func(*checkpointcontract.CheckpointReceipt){
		"previous boot": func(receipt *checkpointcontract.CheckpointReceipt) {
			receipt.LifetimeClosure, receipt.WorkerWaitSHA256 = lifetimeclosure.LifetimeClosureLegacyPreviousBoot, ""
		},
		"unregistered": func(receipt *checkpointcontract.CheckpointReceipt) {
			receipt.LifetimeClosure, receipt.TerminationSHA256 = lifetimeclosure.LifetimeClosureUnregisteredRecovered, ""
		},
		"unlaunched": func(receipt *checkpointcontract.CheckpointReceipt) {
			receipt.TerminationSHA256, receipt.WorkerWaitSHA256, receipt.UnlaunchedSHA256 = "", "", digest
		},
	}
	for name, mutate := range refused {
		receipt := journaltest.CheckpointedReceipt(operation, candidate)
		mutate(&receipt)
		if err := operation.RecordCheckpointReceipt(t.Context(), receipt); !errors.Is(err, taskfault.ErrIdentityMismatch) {
			t.Fatalf("%s: checkpoint success error=%v, want identity mismatch", name, err)
		}
	}
	if _, err := operation.CheckpointReceipt(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("refused checkpoint success was written: %v", err)
	}
}
