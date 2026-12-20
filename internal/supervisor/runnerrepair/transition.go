package runnerrepair

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/runnerrepair/inspectionqueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/runnerrepair/internal/queuelabel"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/runnerrepair/internal/receipts"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/runnerrepair/taskqueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func repairQueuedRunnerCommandsToTarget(ctx context.Context, store *taskdir.Store, supervisor *pueue.Client, targetRunner string) error {
	replacements, err := collectQueuedRunnerCommandReplacements(ctx, store, supervisor, targetRunner)
	if err != nil || len(replacements) == 0 {
		return err
	}
	return supervisor.ReplaceQueuedRunnerCommands(ctx, replacements)
}

func collectQueuedRunnerCommandReplacements(ctx context.Context, store *taskdir.Store, supervisor *pueue.Client, targetRunner string) ([]queueprotocol.RunnerCommandReplacement, error) {
	snapshot, err := supervisor.Snapshot(ctx)
	if err != nil {
		return nil, err
	}
	prefix := "delegate:" + store.RootID + ":"
	replacements := make([]queueprotocol.RunnerCommandReplacement, 0)
	for _, job := range snapshot.Jobs {
		if job.State != queueprotocol.StateQueued && job.State != queueprotocol.StateStashed {
			continue
		}
		replacement, eligible, prepareErr := prepareQueuedRunnerCommandForJob(ctx, store, supervisor, job, prefix)
		if prepareErr != nil {
			return nil, prepareErr
		}
		if !eligible {
			continue
		}
		replacements = append(replacements, replacement)
	}
	if len(replacements) == 0 {
		return nil, nil
	}
	previousRunners, err := receipts.RecordedPaths(ctx, store)
	if err != nil {
		return nil, err
	}
	for i := range replacements {
		replacements[i].NewRunner = targetRunner
		replacements[i].PreviousManagedRunners = previousRunners
	}
	if err = authorizeQueuedInspectionRunnerUpgrades(ctx, store, replacements); err != nil {
		return nil, err
	}
	if err = taskqueue.RecordQueued(ctx, store, replacements); err != nil {
		return nil, err
	}
	return replacements, nil
}

func authorizeQueuedInspectionRunnerUpgrades(ctx context.Context, store *taskdir.Store, replacements []queueprotocol.RunnerCommandReplacement) error {
	for _, replacement := range replacements {
		if !replacement.Inspection {
			continue
		}
		target, err := PlanQueuedRunnerRepairTarget(replacement.NewRunner)
		if err != nil {
			return err
		}
		if err := AuthorizeQueuedInspectionRunnerUpgrade(ctx, store, replacement, target); err != nil {
			return err
		}
	}
	return nil
}

func prepareQueuedRunnerCommandForJob(ctx context.Context, store *taskdir.Store, supervisor *pueue.Client, job queuestatus.Job, taskPrefix string) (queueprotocol.RunnerCommandReplacement, bool, error) {
	if job.Label == nil {
		return queueprotocol.RunnerCommandReplacement{}, false, nil
	}
	taskID, inspectionWorker, matched := queuelabel.Parse(store.RootID, *job.Label, taskPrefix)
	if !matched {
		return queueprotocol.RunnerCommandReplacement{}, false, nil
	}
	if inspectionWorker {
		return inspectionqueue.PrepareQueuedInspectionRunnerCommand(ctx, store, supervisor, job, taskID)
	}
	return taskqueue.Prepare(ctx, store, supervisor, job, taskID)
}

// ensurePrivateQueuedRunnerRepair performs the queue-wide migration at most
// once for one supervisor generation and target managed runner. New tasks use
// the target directly, while this transition repairs rows admitted by an
// earlier Delegate build. The receipt is published only after the exact Pueue
// replacement operation succeeds; an interruption retries safely.
func EnsurePrivateQueuedRunnerRepair(store *taskdir.Store, supervisor *pueue.Client, runnerExecutable string) error {
	if store == nil || supervisor == nil || !supervisorroot.IsPrivateConfig(store.Root, supervisor.Binding().ConfigPath) {
		return nil
	}
	target, err := PlanQueuedRunnerRepairTarget(runnerExecutable)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), pueue.RunnerCommandUpgradeTimeout)
	defer cancel()
	return EnsurePrivateQueuedRunnerRepairContext(ctx, store, supervisor, target)
}

func EnsurePrivateQueuedRunnerRepairContext(ctx context.Context, store *taskdir.Store, supervisor *pueue.Client, target RunnerRepairTarget) error {
	if ctx == nil {
		return context.Canceled
	}
	receipt, name, err := newRunnerRepairReceipt(store, supervisor, target)
	if err != nil {
		return err
	}
	for {
		complete, receiptErr := receipts.Current(ctx, store, name, receipt, taskdir.ProveControlReads)
		if receiptErr != nil {
			return receiptErr
		}
		if complete {
			return nil
		}
		acquired, transitionErr := pueue.TryWithPrivateTransition(ctx, store.Root, func() error {
			return repairPrivateQueuedRunnerTransition(ctx, store, supervisor, target, name, receipt)
		})
		if transitionErr != nil {
			return transitionErr
		}
		if acquired {
			return nil
		}
		if transitionErr = pueue.WaitForPrivateTransition(ctx, store.Root); transitionErr != nil {
			return transitionErr
		}
	}
}

func repairPrivateQueuedRunnerTransition(ctx context.Context, store *taskdir.Store, supervisor *pueue.Client, target RunnerRepairTarget, name string, receipt receipts.Record) error {
	// Another elected owner may have completed the same transition before
	// this caller acquired transition.lock. Recheck the immutable receipt
	// before reading or changing any queue row.
	complete, err := receipts.Current(ctx, store, name, receipt, taskdir.ProveControlReads)
	if err != nil || complete {
		return err
	}
	if err = target.ValidateExecutable(target.executable); err != nil {
		return err
	}
	if err = repairQueuedRunnerCommandsToTarget(ctx, store, supervisor, target.executable); err != nil {
		return err
	}
	return receipts.Publish(ctx, store, name, receipt)
}

func newRunnerRepairReceipt(store *taskdir.Store, supervisor *pueue.Client, target RunnerRepairTarget) (receipts.Record, string, error) {
	if store == nil || supervisor == nil || !supervisorroot.IsPrivateConfig(store.Root, supervisor.Binding().ConfigPath) {
		return receipts.Record{}, "", task.ErrInvalidPermit
	}
	if err := target.ValidateExecutable(target.executable); err != nil {
		return receipts.Record{}, "", err
	}
	return receipts.New(store.Root, supervisor.RuntimeBinding(), target.executable)
}
