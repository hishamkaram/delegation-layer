package workspaceadmissionview

import (
	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	workspaceadmission "github.com/hishamkaram/delegation-layer/internal/workspaces/admission"

	"github.com/hishamkaram/delegation-layer/internal/app/shellword"

	workspacedescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"
	workspacepending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"

	"github.com/hishamkaram/delegation-layer/internal/app/failureview"
)

func Finish(root string, finished workspaceadmission.AdmissionFinish, result controlresponse.Envelope, code int, cause error) (controlresponse.Envelope, int, error) {
	if finished.AbortError != nil {
		result, code, cause = commandfailure.AfterClose(result, code, cause, finished.AbortError)
	}
	result.Workspace = &finished.Description
	if finished.DescriptionError != nil {
		result, code, cause = commandfailure.AfterClose(result, code, cause, finished.DescriptionError)
	}
	code = Pending(root, finished.OperationID, finished.Description, &result, code, cause)
	return commandfailure.AfterClose(result, code, cause, finished.CloseError)
}

func Pending(root, operationID string, description workspacedescription.Description, envelope *controlresponse.Envelope, current int, cause error) int {
	if workspacepending.PendingError(cause) && envelope.TaskRecord == "not_created" {
		if description.State == "preparation_failed" {
			envelope.Failure = &failureview.Failure{Code: "workspace_preparation_failed", Stage: "prepare-workspace", NextAction: "stop_and_report"}
			return 1
		}
		code := "workspace_busy"
		if operationID != "" && description.Path == "" {
			code = "workspace_provision_pending"
		}
		envelope.Failure = &failureview.Failure{Code: code, Stage: "prepare-workspace", NextAction: "watch_workspace", RecoveryCommand: StatusCommand(root, description.ID)}
		return 3
	}
	return current
}

func StatusCommand(root, id string) string {
	return "delegate --root " + shellword.Quote(root) + " workspace status " + id + " --watch 30s --json"
}
