package scheduleattempt

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/schedulercleanup"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	schedulerruntime "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime"
	runfailure "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/failure"
)

// Observe takes a second observation of one admission and classifies its
// failure with it. The schedule chose the task ID, so a refused admission alone
// cannot tell that the task does not exist; the observation can prove it.
func Observe(taskID, record string, cause error, observe func(string) (schedulerruntime.TaskState, error)) (schedulerruntime.TaskState, error) {
	if cleanupErr := schedulercleanup.Classify(cause); errors.Is(cleanupErr, runfailure.ErrTaskCleanupUnresolved) {
		return schedulerruntime.TaskState{Attempt: Failure(cause, record)}, cleanupErr
	}
	// WaitForPendingClose makes the ordinary lifecycle's deferred close join its
	// existing owner. Observing/fencing now cannot race this invocation's launch.
	state, observeErr := observe(taskID)
	if cause != nil && state.Observation.FaultCode == "" {
		state.Observation.FaultCode = "admission_failed"
	}
	if record == "unknown" && state.Release != nil && state.Release.Kind == scheduleoccurrence.ReleaseNotCreated {
		record = "not_created"
	}
	state.Attempt = Failure(cause, record)
	return state, errors.Join(cause, observeErr)
}
