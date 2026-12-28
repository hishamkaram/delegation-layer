package dispatchview

import (
	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/creationview"
	"github.com/hishamkaram/delegation-layer/internal/app/dispatchcustody"
	"github.com/hishamkaram/delegation-layer/internal/app/dispatchfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/existingview"
	"github.com/hishamkaram/delegation-layer/internal/app/exitcode"
	"github.com/hishamkaram/delegation-layer/internal/app/resourceview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/workspaceadmissionview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
)

func Result(observed dispatchresult.DispatchResult) (controlresponse.Envelope, int, error) {
	response := controlresponse.New("dispatch")
	response.RootID, response.TaskID = observed.RootID, observed.TaskID
	response.TaskRecord = Record(observed.Record)
	response.InteractionMode = interactionMode(observed)
	response.Team = observed.Team.Clone()
	result, code, cause := primary(response, observed)
	if observed.Workspace != nil {
		result, code, cause = workspaceadmissionview.Finish(observed.Root, *observed.Workspace, result, code, cause)
	}
	result, code, cause = commandfailure.AfterClose(result, code, cause, observed.StoreCloseError)
	result, code, cause = dispatchcustody.Project(result, code, cause, observed.StoreCleanup)
	result.ResourceAdmission = resourceview.Project(observed.Resources, cause)
	return result, code, cause
}

func primary(response controlresponse.Envelope, observed dispatchresult.DispatchResult) (controlresponse.Envelope, int, error) {
	if observed.Existing != nil {
		return existingview.Result(response, observed.Provider, *observed.Existing)
	}
	if observed.Creation != nil {
		return creationview.Result(response, observed.Provider, *observed.Creation)
	}
	fallback := 1
	switch observed.Phase {
	case dispatchresult.DispatchValidate, dispatchresult.DispatchWorkspace, dispatchresult.DispatchProviderSelection:
		fallback = 2
	case dispatchresult.DispatchOpenState, dispatchresult.DispatchProviderLookup, dispatchresult.DispatchPredecessor, dispatchresult.DispatchOpenTask:
	case dispatchresult.DispatchGenerateID, dispatchresult.DispatchResources:
		return commandfailure.Result(response, observed.Failure, 1)
	}
	if code, teamFailure := dispatchfailure.TeamExitCode(observed.Failure); teamFailure {
		fallback = code
	}
	return commandfailure.Result(response, observed.Failure, exitcode.Classify(observed.Failure, fallback))
}

// interactionMode prefers the saved task a retry found over the mode this
// request settled, and names none when that task was not accepted.
func interactionMode(observed dispatchresult.DispatchResult) interactionmode.Mode {
	if observed.Existing != nil && observed.Existing.Creation == nil {
		return observed.Existing.InteractionMode
	}
	return observed.InteractionMode
}

func Record(record dispatchresult.TaskRecordPresence) string {
	switch record {
	case dispatchresult.RecordUnknown:
		return "unknown"
	case dispatchresult.RecordAbsent:
		return "not_created"
	case dispatchresult.RecordCreated:
		return "created"
	}
	return "unknown"
}
