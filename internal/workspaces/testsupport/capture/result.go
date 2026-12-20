package capture

import (
	"github.com/hishamkaram/delegation-layer/internal/task"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	artifactcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/artifact"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
)

func SuccessfulCaptureResult(operation *workspaceoperation.Operation) workspace.OperationResult {
	return workspace.OperationResult{
		SchemaVersion: task.SchemaVersion, OperationID: operation.Request().OperationID, RequestSHA256: operation.Digest(), Status: "succeeded",
		Artifacts: []artifactcontract.Artifact{{Name: "diff.patch", Omitted: "limit"}, {Name: "name-status.z", Omitted: "limit"}},
	}
}
