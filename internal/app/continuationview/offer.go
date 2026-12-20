package continuationview

import (
	"github.com/hishamkaram/delegation-layer/internal/app/failureview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/resumption"
)

func Offer(response *controlresponse.Envelope, root string, offer *resumption.ContinuationOffer) {
	if response == nil || offer == nil {
		return
	}
	response.Status = string(offer.Cause)
	response.Continuation = &controlresponse.Continuation{
		Resumable: offer.Resumable, Mode: offer.Mode,
		PredecessorID: offer.PredecessorID, SessionSource: string(offer.SessionSource), Reason: offer.Reason,
	}
	if offer.Resumable {
		response.Continuation.ContinueCommand = Command(root, offer.PredecessorID, offer.CommandRunner, offer.Supervisor)
	}
	switch {
	case offer.Cause == resumption.ContinuationInterrupted:
		failure := failureview.Failure{Code: "task_interrupted", Stage: response.Command, NextAction: "stop_and_report"}
		if offer.Resumable {
			failure.NextAction = "continue_task"
		}
		response.Failure = &failure
	case offer.Cancelled && response.Outcome == nil:
		// A committed or rejected outcome stays the authoritative result.
		response.Failure = &failureview.Failure{Code: "task_cancelled", Stage: response.Command, NextAction: "stop_and_report"}
	case offer.Cause == resumption.ContinuationIdleTimedOut:
		next := "stop_and_report"
		if offer.Resumable {
			next = "continue_task"
		}
		response.Failure = &failureview.Failure{Code: "task_idle_timed_out", Stage: response.Command, NextAction: next}
	}
}
