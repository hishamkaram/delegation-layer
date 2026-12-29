package nativeview

import (
	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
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

// AnsweredFailure describes a reply that lost to an earlier one. It returns nil
// for any other error, including a lost reply that also met another fault.
func AnsweredFailure(err error) *failureview.Failure {
	failure := taskread.Classify("observe", err)
	if failure.WinnerMessageID == "" {
		return nil
	}
	return project(failure)
}

func Failure(response controlresponse.Envelope, err error) (controlresponse.Envelope, int, error) {
	failure := taskread.Classify("observe", err)
	response.Failure = project(failure)
	return commandfailure.Result(response, failure, 1)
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
