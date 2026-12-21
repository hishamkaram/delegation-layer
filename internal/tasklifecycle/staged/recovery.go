package staged

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorscheduling "github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling"
	supervisorsubmission "github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling/submission"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/stagerace"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/receiptmatch"
)

func prepareScheduling(ctx context.Context, root string, td *taskdir.TaskDir, client *pueue.Client) error {
	if err := td.RequireTaskLaunchPermissionContext(ctx); err != nil {
		return err
	}
	if !supervisorroot.IsPrivateConfig(root, client.Binding().ConfigPath) {
		return nil
	}
	controlContext, cancel := context.WithTimeout(ctx, pueue.PrivateStatusObservationTimeout)
	defer cancel()
	return supervisorscheduling.EnsureAdmissionSchedulingContext(controlContext, root, client)
}

func RecoverStagedSubmission(ctx context.Context, root string, td *taskdir.TaskDir, client *pueue.Client, observation queueobservation.Observation) (result queueobservation.Observation, resultErr error) {
	defer func() {
		if errors.Is(resultErr, prooferr.ErrUncertainDurability) {
			result = projected.PendingQueue(result)
		}
	}()
	if err := prepareScheduling(ctx, root, td, client); err != nil {
		return observation, err
	}
	commit := func(current queueobservation.Observation) error {
		receipt, err := current.Receipt()
		if err != nil {
			return err
		}
		// Recovery decides the receipt from a submission it found, which
		// another process may have published without its barrier.
		return td.RecordRecoveredSupervisorReceiptContext(ctx, *receipt)
	}
	if err := td.RequireTaskLaunchPermissionContext(ctx); err != nil {
		return observation, err
	}
	recovered, err := client.RecoverStagedWithGate(ctx, observation.Identity, observation.NumericTaskID, supervisorsubmission.SubmissionGate(root), commit)
	if !stagerace.CanReobserve(recovered.State, recovered.Pending != nil, err) {
		return recovered, err
	}
	proof, receiptErr := receiptmatch.ReadForAdmission(td)
	if receiptErr != nil || proof.Receipt().NumericTaskID != observation.NumericTaskID {
		return recovered, errors.Join(err, receiptErr)
	}
	current, observeErr := client.ReconcileStatus(ctx, observation.Identity)
	if observeErr != nil || !current.Matched || current.NumericTaskID != observation.NumericTaskID {
		return current, errors.Join(err, observeErr)
	}
	switch current.State {
	case queueprotocol.StateQueued, queueprotocol.StateRunning, queueprotocol.StateEnded:
		return current, proof.RequireMatch(current)
	case queueprotocol.StateUnknown, queueprotocol.StateStashed:
		return current, err
	}
	return current, err
}
