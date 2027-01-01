package nativeview

import (
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/controlinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"

	"github.com/hishamkaram/delegation-layer/internal/app/failureview"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
)

// Authority/cleanup failures cannot release bytes from a successful earlier
// read. Ordinary refresh errors may retain independently validated task facts.
func Clear(response *controlresponse.Envelope) {
	response.TaskRead, response.TaskObservation, response.NativeRead = nil, nil, nil
	response.Interaction, response.Delivery, response.Cursor = nil, nil, nil
	response.Events, response.Raw, response.Outcome, response.Payload = nil, nil, nil, nil
	response.EvidenceSHA256, response.Status = "", ""
	response.Admission, response.Liveness, response.Publication = task.AdmissionUnknown.String(), task.LivenessUndetermined.String(), task.PublicationUnknown.String()
}

func project(failure *taskread.Error) *failureview.Failure {
	return &failureview.Failure{Code: string(failure.Code), ReasonCode: failure.ReasonCode, Stage: failure.Stage, NextAction: failure.NextAction, WinnerMessageID: failure.WinnerMessageID}
}

// RefusedMessage describes a refused message. It returns nil for any other
// error, including a refusal beside another fault.
func RefusedMessage(err error) *failureview.Failure {
	failure := taskread.Classify("observe", err)
	refusals := []taskread.Code{taskread.InteractionUnavailable, taskread.InteractionConflict, taskread.InteractionClosed, taskread.InteractionRequestInvalid}
	if !slices.Contains(refusals, failure.Code) {
		return nil
	}
	return project(failure)
}

func Failure(response controlresponse.Envelope, err error) (controlresponse.Envelope, int, error) {
	failure := taskread.Classify("observe", err)
	response.Failure = project(failure)
	return commandfailure.Result(response, failure, 1)
}

// InvalidInput reports a request that the caller must correct. It names an
// unreadable JSON input; any other cause is the request's own content.
func InvalidInput(response controlresponse.Envelope, stage string, err error) (controlresponse.Envelope, int, error) {
	return Failure(response, invalidInput(stage, err))
}

func invalidInput(stage string, err error) *taskread.Error {
	failure := taskread.Failure(taskread.InvalidRequest, stage, err)
	if unusable := controlinput.Of(err); unusable != nil {
		failure.ReasonCode, failure.Message = unusable.ReasonCode, unusable.Error()
		failure.NextAction = "correct_request"
	}
	return failure
}

// UnusableInput describes a JSON input that could not be used. It returns nil
// for any other error, including an unusable input beside another fault.
func UnusableInput(err error) *failureview.Failure {
	if controlinput.Of(err) == nil {
		return nil
	}
	return project(invalidInput("input", err))
}

func AfterClose(result controlresponse.Envelope, code int, cause, err error) (controlresponse.Envelope, int, error) {
	if err != nil {
		Clear(&result)
		failure := taskread.Classify("close", err)
		result, code, cause = commandfailure.AfterClose(result, code, cause, failure)
		result.Failure = project(failure)
	}
	return result, code, cause
}
