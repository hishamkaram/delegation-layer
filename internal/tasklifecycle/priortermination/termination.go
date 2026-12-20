package priortermination

import (
	"context"
	"errors"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/continuationfailure"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/handoff/leaseprobe"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/handoff/priorhandoff"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/queuereconcile"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/stopupdate"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/superroute"
)

func PredecessorTerminated(root string, td *taskdir.TaskDir, req *taskspec.TaskRecord, options superroute.SupervisorOptions) error {
	return PredecessorTerminatedContext(context.Background(), root, td, req, options)
}

func PredecessorTerminatedContext(ctx context.Context, root string, td *taskdir.TaskDir, req *taskspec.TaskRecord, options superroute.SupervisorOptions) error {
	inspection, err := td.InspectDurableContext(ctx)
	if err != nil {
		return continuationfailure.WithReason(continuationfailure.PredecessorObservationFailed, err)
	}
	if inspection.Terminal() {
		if err = leaseprobe.RequireRunnerLeaseRelease(ctx, td); err != nil {
			return err
		}
		return priorhandoff.ReleaseTerminal(ctx, td, req, inspection)
	}
	if handedOff, handoffErr := priorhandoff.ReleaseInterrupted(ctx, td, req); handoffErr != nil {
		return handoffErr
	} else if handedOff {
		return nil
	}
	inspection, err = reconcilePredecessor(ctx, root, td, req, options)
	if err != nil {
		return continuationfailure.WithReason(continuationfailure.PredecessorReconciliationFailed, err)
	}
	if inspection.Terminal() && inspection.Outcome != nil {
		return priorhandoff.ReleaseTerminal(ctx, td, req, inspection)
	}
	if handedOff, handoffErr := priorhandoff.ReleaseInterrupted(ctx, td, req); handoffErr != nil {
		return handoffErr
	} else if handedOff {
		return nil
	}
	return priorhandoff.MissingOutcome()
}

func reconcilePredecessor(ctx context.Context, root string, td *taskdir.TaskDir, req *taskspec.TaskRecord, options superroute.SupervisorOptions) (*taskfacts.TaskInspection, error) {
	_, meta, spec, metaHash, err := td.PreparedIdentity()
	if err != nil {
		return nil, err
	}
	var response projected.Observation
	observation, err := queuereconcile.ReconcileStatus(ctx, root, td, req, meta, spec, metaHash, options, &response)
	if err != nil {
		return nil, err
	}
	if err = stopupdate.UpdateStatusStops(ctx, td, &response, observation); err != nil {
		return nil, err
	}
	if observation.State != queueprotocol.StateEnded {
		return nil, errors.Join(queueprotocol.ErrUnknown, response.MaintenanceError)
	}
	return td.InspectDurableContext(ctx)
}
