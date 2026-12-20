package group

import (
	"context"
	"fmt"

	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	supervisorcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/control"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// UpgradeInspectionCleanupDue is passive. In particular historical A while B
// owns the root is replayed without opening B's migration or installed pair.
func UpgradeInspectionCleanupDue(ctx context.Context, store *taskdir.Store, operation upgradestate.UpgradeOperationID) (due bool, resultErr error) {
	if store == nil {
		return false, task.ErrInvalidPermit
	}
	inspect := func(locked context.Context) error {
		pin, err := store.PinRootContext(locked)
		if err != nil {
			return err
		}
		target, eligible, err := pueue.PrivateUpgradeInspectionTargetWithLock(locked, pin, operation)
		if err != nil || !eligible {
			return err
		}
		generation, err := supervisorgeneration.ResolveGenerationWithLock(locked, store, target)
		due = generation.GroupCleanupDue
		return err
	}
	if pueue.RequireRuntimeRestartBootstrap(ctx, store.Root) == nil {
		resultErr = inspect(ctx)
		return due, resultErr
	}
	resultErr = pueue.WithSupervisorLeaseContext(ctx, store.Root, inspect)
	return due, resultErr
}

// CompleteUpgradeInspectionWithLock writes only the derived inspection edge.
// The resident owns EX and the generation commit guard; private control retains
// A, its exact target and all daemon Start/Wait authority. Empty A is ordinary
// current-generation maintenance, never permission to begin an upgrade.
func CompleteUpgradeInspectionWithLock(ctx context.Context, store *taskdir.Store, pin taskdir.RootPin, operation upgradestate.UpgradeOperationID, client *pueue.Client, guard pueue.PrivateGenerationGuard) error {
	if store == nil || client == nil || guard == nil {
		return supervisorcontrol.ErrInfrastructureAuthorityUnavailable
	}
	if err := pueue.RequireRuntimeRestartBootstrap(ctx, store.Root); err != nil {
		return err
	}
	generation, err := upgradeInspectionGeneration(ctx, store, pin, operation, client.Binding())
	if err != nil || !generation.GroupCleanupDue {
		return err
	}
	if err = inspectPublishedMigrationQueue(ctx, store, client); err != nil {
		return err
	}
	return guard.GuardPrivateGenerationCommit(ctx, store.Root, func() error {
		current, checkErr := upgradeInspectionGeneration(ctx, store, pin, operation, client.Binding())
		if checkErr != nil || current != generation {
			return prooferr.Classify(taskfault.ErrIdentityMismatch, checkErr)
		}
		successor := supervisorgeneration.InspectionGroup(store.RootID, generation.Active)
		if err := inspectiongroup.PrepareGroupMigration(ctx, store, generation.GroupHead, successor); err != nil {
			return err
		}
		return inspectiongroup.CompleteGroupMigration(ctx, store, generation.GroupHead, successor)
	})
}

func upgradeInspectionGeneration(ctx context.Context, store *taskdir.Store, pin taskdir.RootPin, operation upgradestate.UpgradeOperationID, binding supervisorref.SupervisorRef) (supervisorgeneration.Generation, error) {
	target, eligible, err := pueue.PrivateUpgradeInspectionTargetWithLock(ctx, pin, operation)
	if err != nil || !eligible || target != binding || pin.Root() != store.Root || pin.RootID() != store.RootID {
		return supervisorgeneration.Generation{}, prooferr.Classify(taskfault.ErrIdentityMismatch, err)
	}
	// Completion acts on this generation, also when it finds nothing due.
	generation, err := supervisorgeneration.ProveGenerationWithLock(ctx, store, target)
	if err != nil {
		return supervisorgeneration.Generation{}, err
	}
	if !generation.PrivateAuthority || generation.Active != target {
		return supervisorgeneration.Generation{}, taskfault.ErrIdentityMismatch
	}
	if !generation.GroupCleanupDue {
		return generation, nil
	}
	_, complete, err := supervisorgeneration.PrivateMigrationPredecessorWithLock(ctx, store.Root, generation.GroupHead.Supervisor, target)
	if err != nil || !complete {
		return supervisorgeneration.Generation{}, prooferr.Classify(task.ErrEvidenceFault, err)
	}
	proposals, err := inspectiongroup.ProveGroupMigrationSuccessorsOf(ctx, store, generation.GroupHead)
	if err != nil {
		return supervisorgeneration.Generation{}, err
	}
	for _, proposal := range proposals {
		if proposal != target {
			return supervisorgeneration.Generation{}, fmt.Errorf("%w: conflicting inspection migration proposal", task.ErrEvidenceFault)
		}
	}
	return generation, nil
}
