package scheduleattempt

import (
	"github.com/hishamkaram/delegation-layer/internal/app/dispatchfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/failureview"

	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
)

func Failure(err error, record string) *scheduleoccurrence.AttemptFailure {
	if err == nil {
		return nil
	}
	failure := dispatchfailure.Classify(err, record)
	next := failure.NextAction
	switch next {
	case "correct_request":
		next = "recreate_schedule"
	case "check_status":
		next = "inspect_schedule_execution"
	case "retry_later", "retry_dispatch", "watch_workspace":
		next = "wait_next_occurrence"
	}
	return &scheduleoccurrence.AttemptFailure{Code: failure.Code, Stage: failure.Stage, NextAction: next, Message: failureview.Message(failure.Code)}
}
