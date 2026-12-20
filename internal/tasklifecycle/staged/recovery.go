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
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/receiptmatch"
)

func RecoverStagedSubmission(ctx context.Context, root string, td *taskdir.TaskDir, client *pueue.Client, observation queueobservation.Observation) (queueobservation.Observation, error) {
	if err := td.RequireTaskLaunchPermissionContext(ctx); err != nil {
		return observation, err
	}
	if supervisorroot.IsPrivateConfig(root, client.Binding().ConfigPath) {
		controlContext, cancel := context.WithTimeout(ctx, pueue.PrivateStatusObservationTimeout)
		repairErr := supervisorscheduling.EnsureAdmissionSchedulingContext(controlContext, root, client)
		cancel()
		if repairErr != nil {
			return observation, repairErr
		}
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
	if err == nil || !errors.Is(err, queueprotocol.ErrUnknown) {
		return recovered, err
	}
	receipt, receiptErr := td.ReadSupervisorReceipt()
	if receiptErr != nil || receipt.NumericTaskID != observation.NumericTaskID {
		return recovered, errors.Join(err, receiptErr)
	}
	current, observeErr := client.ReconcileStatus(ctx, observation.Identity)
	if observeErr != nil || !current.Matched || current.NumericTaskID != observation.NumericTaskID {
		return current, errors.Join(err, observeErr)
	}
	switch current.State {
	case queueprotocol.StateQueued, queueprotocol.StateRunning, queueprotocol.StateEnded:
		return current, receiptmatch.RequireDurableSupervisorReceipt(td, current)
	case queueprotocol.StateUnknown, queueprotocol.StateStashed:
		return current, err
	}
	return current, err
}
