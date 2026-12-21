package leaseprobe

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/collectionwait"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/continuationfailure"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/handoff/internal/releasewait"
)

// RequireRunnerLeaseRelease proves the predecessor's runner released its run
// lease. The probe cannot tell the runner from a brief holder of the same lock,
// such as a concurrent continuation validating its session release proof, so
// it retries within the same bound as session release contention before
// reporting the lease busy.
func RequireRunnerLeaseRelease(ctx context.Context, td *taskdir.TaskDir) error {
	acquisition, cancel := context.WithTimeout(ctx, releasewait.AcquisitionLimit)
	defer cancel()
	deadline, _ := acquisition.Deadline()
	for {
		released, err := td.RunnerLeaseReleased()
		if err != nil {
			return continuationfailure.WithReason(continuationfailure.PredecessorRunnerLeaseObservationFailed, err)
		}
		if released {
			return nil
		}
		if !collectionwait.Next(acquisition, deadline) {
			return continuationfailure.WithReason(continuationfailure.PredecessorRunnerLeaseBusy, task.ErrSessionBusy)
		}
	}
}
