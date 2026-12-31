package taskview

import (
	"github.com/hishamkaram/delegation-layer/internal/app/continuationview"
	"github.com/hishamkaram/delegation-layer/internal/app/failureview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/settlementview"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
)

const (
	CancelledBeforeLaunch = "cancelled_before_launch"
	CancellationMessage   = "task cancelled before provider launch, no result to collect"
)

func Apply(response *controlresponse.Envelope, observed projected.Observation, root string) {
	FillInspection(response, observed.Inspection)
	if observed.Interaction != nil {
		response.Interaction, response.InteractionProvider = observed.Interaction, observed.InteractionProvider
	}
	if observed.AdmissionObserved {
		response.Admission = observed.Admission.String()
	}
	if observed.LivenessObserved {
		response.Liveness = observed.Liveness.String()
	}
	if observed.Supervisor != nil {
		response.Supervisor = observed.Supervisor
		response.Pending = nil
	}
	if observed.Pending != "" {
		response.Pending = &controlresponse.Pending{Kind: string(observed.Pending)}
	}
	if observed.StopsRead {
		response.Stops = Stops(observed.Stops)
	}
	if observed.Raw != nil {
		response.Raw = observed.Raw
	}
	if observed.CancelledBeforeLaunch && response.Outcome == nil {
		response.Status = CancelledBeforeLaunch
		response.Failure = &failureview.Failure{Code: "task_cancelled", Stage: response.Command, NextAction: "stop_and_report"}
		return
	}
	continuationview.Offer(response, root, observed.Continuation)
	if record := observed.OperatorDisposition; record != nil && response.Outcome == nil {
		response.Settlement = settlementview.Task(record.Challenge, record)
		response.Status, response.Liveness = "administratively_settled", task.LivenessUndetermined.String()
		response.Pending, response.Continuation = nil, nil
		response.Failure = &failureview.Failure{Code: "administrative_settlement", Stage: response.Command, NextAction: "stop_and_report"}
	}
}
