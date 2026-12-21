package scheduleattempt

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/schedulercleanup"
	schedulerruntime "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime"
	runfailure "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/failure"
)

// Observe classifies one admission before taking a second observation.
func Observe(taskID, record string, cause error, observe func(string) (schedulerruntime.TaskState, error)) (schedulerruntime.TaskState, error) {
	attempt := Failure(cause, record)
	if cleanupErr := schedulercleanup.Classify(cause); errors.Is(cleanupErr, runfailure.ErrTaskCleanupUnresolved) {
		return schedulerruntime.TaskState{Attempt: attempt}, cleanupErr
	}
	// WaitForPendingClose makes the ordinary lifecycle's deferred close join its
	// existing owner. Observing/fencing now cannot race this invocation's launch.
	state, observeErr := observe(taskID)
	if cause != nil && state.Observation.FaultCode == "" {
		state.Observation.FaultCode = "admission_failed"
	}
	state.Attempt = attempt
	return state, errors.Join(cause, observeErr)
}
