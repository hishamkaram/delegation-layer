package workspaceadmissionview

import (
	"github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
)

func ContinuationFailure(root string, response controlresponse.Envelope, cause error) (controlresponse.Envelope, int, error) {
	result, code, cause := commandfailure.Result(response, failure.WithStage("prepare-workspace", cause), 1)
	if response.Workspace != nil {
		code = Pending(root, "", *response.Workspace, &result, code, cause)
	}
	return result, code, cause
}
