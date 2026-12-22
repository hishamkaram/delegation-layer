package work

import (
	"context"
	"errors"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app/upgradejournal"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/stop/cancelcmd"
)

// Cancel requests one task stop. The caller retains the installation
// decision and must wait for independent closure through the drain owner.
func (r Runtime) Cancel(ctx context.Context, root, id string) (resultErr error) {
	op, err := upgradestate.ParseUpgradeOperationID(string(r.Options.CoordinatedUpgrade))
	if err != nil {
		return err
	}
	store, err := taskdir.OpenStoreWithPredicatesContext(ctx, root, r.Registry)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, store.Close()) }()
	td, err := store.OpenTask(id)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, td.Close()) }()
	var active bool
	err = pueue.WithExistingBootstrapLockContext(ctx, root, func(locked context.Context) error {
		var checkErr error
		active, checkErr = r.confirmTarget(locked, store, td)
		return checkErr
	})
	if err != nil || !active {
		return err
	}
	// Stop request IDs are task-local. Reusing the verified operation's
	// random ID lets the stop journal resolve a lost cancellation response.
	requestID := strings.TrimPrefix(string(op), "upgrade-v1:")
	_, err = cancelcmd.CancelWithRequestIDContext(ctx, root, td, requestID, r.Options, r.Lookup, r.openControl)
	return err
}

func (r Runtime) confirmTarget(ctx context.Context, store *taskdir.Store, td *taskdir.TaskDir) (bool, error) {
	active, found, err := upgradejournal.Active(ctx, store)
	if err != nil {
		return false, err
	}
	if !found || !active.Coordinated || active.OperationID != r.Options.CoordinatedUpgrade || active.Phase != upgradestate.UpgradeDraining {
		return false, upgradestate.ErrPrivateUpgradeOperation
	}
	queue, err := r.snapshot(ctx, store)
	if err != nil {
		return false, err
	}
	inspection, err := td.InspectDurableContext(ctx)
	if err != nil || inspection.Terminal() || inspection.SealExists {
		return false, err
	}
	return queue.prepareCancellation(ctx, store.Root, td)
}

func (queue snapshot) prepareCancellation(ctx context.Context, root string, td *taskdir.TaskDir) (bool, error) {
	for _, candidate := range queue.active {
		if candidate.id != td.TaskID {
			continue
		}
		observed, matchErr := queue.match(ctx, root, td, candidate.job, true)
		if matchErr != nil {
			return false, matchErr
		}
		if observed.Identity.NumericTaskID == nil {
			// Commit only the verified stashed receipt. Normal submission
			// recovery also enqueues the task and is unsuitable for a stop.
			receipt, receiptErr := observed.Receipt()
			if receiptErr != nil {
				return false, receiptErr
			}
			if err := td.RecordRecoveredSupervisorReceiptContext(ctx, *receipt); err != nil {
				return false, err
			}
		}
		return true, ctx.Err()
	}
	return false, protocol.ErrUnknown
}

func (r Runtime) openControl(ctx context.Context, root string, saved supervisorref.SupervisorRef, source infrabinding.SavedBindingSource, options pueue.Options, _ installation.ExecutableLookup) (*pueue.Client, error) {
	if err := source.ValidateBinding(saved); err != nil {
		return nil, err
	}
	client, err := pueue.ProbeSavedPrivateUpgradeControl(ctx, root, saved, options, r.selector(root, saved))
	if client == nil && err == nil {
		return nil, protocol.ErrUnknown
	}
	return client, err
}
