package capture

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

func RecordRecoveredCaptureCandidate(t *testing.T, fixture *recoveryfixture.RecoveryFixture, operation *workspaceoperation.Operation) {
	t.Helper()
	source := recoveryfixture.RecoverySource(fixture)
	if err := fixture.Resource.RecordSource(t.Context(), source); err != nil {
		t.Fatal(err)
	}
	candidate := capturecontract.CaptureCandidate{
		SchemaVersion: task.SchemaVersion, WorkspaceID: fixture.Resource.Request().WorkspaceID, OperationID: operation.Request().OperationID, Subject: operation.Request().Subject,
		BaseOID: source.BaseOID, ObservedHEAD: strings.Repeat("e", 40), TreeOID: strings.Repeat("f", 40), ObjectFormat: source.ObjectFormat,
		SnapshotRef: "refs/delegate/capture-" + operation.Request().OperationID,
	}
	if err := fixture.Resource.RecordCaptureCandidate(t.Context(), candidate); err != nil {
		t.Fatal(err)
	}
	if err := operation.RecordResult(t.Context(), SuccessfulCaptureResult(operation)); err != nil {
		t.Fatal(err)
	}
}
