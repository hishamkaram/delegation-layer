package workspacepublication

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/diskbarrier"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	artifactcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/artifact"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceworker "github.com/hishamkaram/delegation-layer/internal/workspaces/worker"
	workerfailure "github.com/hishamkaram/delegation-layer/internal/workspaces/worker/failure"
)

// The worker owns artifact publication ordering. Files are closed and synced
// before their directory entries, then the immutable result may name them.
func Result(ctx context.Context, store *taskdir.Store, operation *workspaceoperation.Operation, result workspace.OperationResult) error {
	if len(result.Artifacts) != 0 {
		if err := diskbarrier.SyncDirectoryEntry(workspaceoperation.ScratchPath(store.Root, operation.Request().OperationID)); err != nil {
			if result.Status != "failed" {
				return err
			}
			// A diagnostic fault must not suppress an already known failure.
			// The result cannot claim artifacts whose entries were not durable.
			result.Artifacts = nil
			return errors.Join(err, operation.RecordResult(ctx, result))
		}
	}
	return operation.RecordResult(ctx, result)
}

func Failure(ctx context.Context, store *taskdir.Store, operation *workspaceoperation.Operation, cause error) error {
	// A failed durability proof is no verdict. Publishing it would turn a
	// transient uncertainty into an immutable failure.
	if errors.Is(cause, prooferr.ErrUncertainDurability) {
		return cause
	}
	result := workspace.OperationResult{SchemaVersion: task.SchemaVersion, OperationID: operation.Request().OperationID, RequestSHA256: operation.Digest(), Status: "failed", ReasonCode: workerfailure.Reason(operation.Request().Kind, cause)}
	artifact, diagnosticErr := workspaceworker.WriteFailureDiagnostic(store, operation, cause)
	if diagnosticErr == nil {
		result.Artifacts = []artifactcontract.Artifact{artifact}
	}
	return errors.Join(cause, diagnosticErr, Result(ctx, store, operation, result))
}
