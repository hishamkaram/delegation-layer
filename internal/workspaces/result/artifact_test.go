package result_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	artifactcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/artifact"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/checkpoint/qualification"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/checkpointtest"
	wsresult "github.com/hishamkaram/delegation-layer/internal/workspaces/result"
	operationfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/operation"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/operationfiles"
)

func TestOrdinaryCheckpointMissingDiagnosticKeepsOriginalError(t *testing.T) {
	store := checkpointtest.NewStore(t)
	operation := checkpointtest.OpenOrdinary(t, store, strings.Repeat("1", 32), time.Now().Add(time.Hour))
	// The helper's diagnostic directory exists; only the named file is gone.
	operationfiles.WriteOperationArtifact(t, store, operation.Request().OperationID, "unrelated", "kept\n")
	diagnostic := artifactcontract.Artifact{Name: workspace.FailureDiagnosticName, Length: 5, SHA256: taskdigest.ComputeSHA256([]byte("gone\n"))}
	checkpointtest.CloseLifetime(t, store, operation, checkpointtest.Native, func() {
		failed := operationfixture.SucceededResult(operation)
		failed.Status, failed.ReasonCode, failed.Artifacts = "failed", "checkpoint_failed", []artifactcontract.Artifact{diagnostic}
		if err := operation.RecordResult(t.Context(), failed); err != nil {
			t.Fatal(err)
		}
	})
	// Every cause must be the original absence: no workspace load is joined.
	err := wsresult.ValidateArtifact(t.Context(), store, operation.Request().OperationID, diagnostic)
	if !task.RecordAbsent(err) || errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("missing ordinary diagnostic = %v, want only the original missing-file error", err)
	}
	if _, err = qualification.QualifyCheckpoint(t.Context(), store, operation); !task.RecordAbsent(err) {
		t.Fatalf("checkpoint with a missing diagnostic = %v, want the missing-file fault", err)
	}
	if _, err = operation.CheckpointReceipt(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("missing diagnostic was qualified: %v", err)
	}
}
