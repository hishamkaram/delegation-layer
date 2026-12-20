package schedulercleanup

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/dispatchcustody"
	"github.com/hishamkaram/delegation-layer/internal/app/scheduleobservation"
	schedulerruntime "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime"
	runfailure "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/failure"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/admissioncleanup"
)

func CloseObservation(state *schedulerruntime.TaskState, resultErr *error, store *taskdir.Store) {
	scheduleobservation.CloseStore(state, resultErr, store)
	*resultErr = Classify(*resultErr)
}

// The scheduler runtime owns the fatal classification. This boundary preserves
// the actual application cleanup projections that keep their resources alive.
func Classify(cause error) error {
	unresolved := admissioncleanup.Unresolved(cause) || prooferr.AnyErrorNode(cause, func(node error) bool {
		var cleanup *dispatchcustody.Error
		return errors.As(node, &cleanup) && cleanup != nil && cleanup.Pending()
	})
	if !unresolved || errors.Is(cause, runfailure.ErrTaskCleanupUnresolved) {
		return cause
	}
	return errors.Join(runfailure.ErrTaskCleanupUnresolved, cause)
}
