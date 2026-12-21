package existingview

import (
	"github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/creationview"
	"github.com/hishamkaram/delegation-layer/internal/app/exitcode"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/submissionview"
	"github.com/hishamkaram/delegation-layer/internal/app/taskview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/existingtask"
)

func Result(response controlresponse.Envelope, provider string, observed existingtask.ExistingTaskResult) (controlresponse.Envelope, int, error) {
	if observed.RootID != "" {
		response.RootID, response.TaskID = observed.RootID, observed.TaskID
	}
	taskview.Apply(&response, observed.Observation, "")
	result, code, cause := primary(response, provider, observed)
	result, code, cause = commandfailure.AfterClose(result, code, cause, observed.TaskCloseError)
	if cause != nil {
		cause = failure.WithStage("existing-task", cause)
		result.SetError(cause)
	}
	return result, code, cause
}

func primary(response controlresponse.Envelope, provider string, observed existingtask.ExistingTaskResult) (controlresponse.Envelope, int, error) {
	if observed.Creation != nil {
		return creationview.Result(response, provider, *observed.Creation)
	}
	if observed.Submission != nil {
		result, code, cause := submissionview.Result(response, *observed.Submission)
		if observed.Retried {
			return submissionview.MarkFailure(result, code, cause)
		}
		return result, code, cause
	}
	if observed.Failure == nil {
		return response, 0, nil
	}
	code := exitcode.Classify(observed.Failure, 1)
	switch observed.Stage {
	case existingtask.ExistingPreparation:
	case existingtask.ExistingProfile, existingtask.ExistingRunnerRefresh:
		code = exitcode.Classify(observed.Failure, 2)
	case existingtask.ExistingExplicitRunner:
		code = 2
	case existingtask.ExistingTerminalRelease, existingtask.ExistingStarted, existingtask.ExistingEnvironment:
		code = 1
	}
	return commandfailure.Result(response, observed.Failure, code)
}
