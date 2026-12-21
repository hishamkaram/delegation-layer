package cancelview

import (
	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/taskview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/stop"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/stop/cancelcmd"

	"github.com/hishamkaram/delegation-layer/internal/app/exitcode"
)

func Result(response controlresponse.Envelope, observed cancelcmd.Cancellation, err error) (controlresponse.Envelope, int, error) {
	taskview.FillInspection(&response, observed.Inspection)
	if observed.Stop != nil {
		stop := stopOutcomeResponse(*observed.Stop)
		response.Stop = &stop
	}
	if observed.StopsRead {
		response.Stops = taskview.Stops(observed.Stops)
	}
	if err != nil {
		code := 1
		if observed.Failure == cancelcmd.CancellationFailureSubmissionRead {
			code = exitcode.Classify(err, code)
		}
		return commandfailure.Result(response, err, code)
	}
	return response, 0, nil
}

func stopOutcomeResponse(outcome stop.Outcome) controlresponse.Stop {
	return controlresponse.Stop{
		RequestID:     outcome.RequestID(),
		Cause:         outcome.Cause(),
		Requested:     outcome.Requested(),
		Matched:       outcome.Matched(),
		Attempted:     outcome.Attempted(),
		Action:        outcome.Action(),
		NumericTaskID: outcome.NumericTaskID(),
		Acknowledged:  outcome.Acknowledged(),
		InFlight:      outcome.InFlight(),
		ObservedState: outcome.ObservedState(),
		Terminated:    outcome.Terminated(),
		Message:       outcome.Message(),
	}
}
