package operation

import (
	"github.com/hishamkaram/delegation-layer/internal/task"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
)

// SucceededResult is the worker's successful helper result for operation.
func SucceededResult(operation *workspaceoperation.Operation) workspace.OperationResult {
	return workspace.OperationResult{SchemaVersion: task.SchemaVersion, OperationID: operation.Request().OperationID, RequestSHA256: operation.Digest(), Status: "succeeded"}
}
