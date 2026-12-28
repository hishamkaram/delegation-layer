package continuationview

import (
	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/resourceview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/workspaceadmissionview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/continuecmd"
)

func Decorate(response *controlresponse.Envelope, cause error, observed continuecmd.ContinuationResult) {
	response.Command = "continue"
	response.ParentTaskID = observed.PredecessorID
	response.Continuation = &controlresponse.Continuation{Resumable: cause == nil, Mode: string(observed.Mode), PredecessorID: observed.PredecessorID}
	if cause == nil {
		response.Continuation.ContinueCommand = Command(observed.Root, response.TaskID, observed.Runner, observed.Supervisor)
	}
	response.Continuation.SessionSource = string(observed.SessionSource)
}

func Failure(observed continuecmd.ContinuationResult) (controlresponse.Envelope, int, error) {
	response := controlresponse.New("continue")
	response.TaskRecord = "not_created"
	response.InteractionMode = observed.InteractionMode
	response.RootID, response.Workspace = observed.RootID, observed.Workspace
	response.ResourceAdmission = resourceview.Project(observed.Resources, observed.Failure)
	code := 1
	switch observed.Phase {
	case continuecmd.ContinueProvider, continuecmd.ContinueValidation, continuecmd.ContinueSession:
		code = 2
	case continuecmd.ContinueWorkspace:
		return workspaceadmissionview.ContinuationFailure(observed.Root, response, observed.Failure)
	case continuecmd.ContinueResolveRoot, continuecmd.ContinueLoadPredecessor, continuecmd.ContinueRunner, continuecmd.ContinueGenerateID, continuecmd.ContinueResources:
	}
	return commandfailure.Result(response, observed.Failure, code)
}
