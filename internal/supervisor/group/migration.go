package group

import (
	"context"
	"errors"
	"fmt"
	"time"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryalias"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/migrationfault"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/quiescence"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func MigrateInspectionSupervisorLocked(ctx context.Context, store *taskdir.Store, supervisor *pueue.Client, timeout time.Duration) error {
	if store == nil || supervisor == nil {
		return errors.New("missing inspection supervisor")
	}
	if err := resumeInspectionSupervisorGenerationWithLock(ctx, store, supervisor); err != nil {
		return err
	}
	present, matches, err := inspectiongroup.GroupHeadMatchesBinding(ctx, store, supervisor.Binding())
	if err != nil {
		return err
	}
	if present && matches {
		if err = prepareInspectionGroupSupervisor(ctx, store, supervisor, true); err != nil {
			return err
		}
	}
	if !present || matches {
		if migrationErr := supervisor.MigratePrivateSupervisorWithLock(ctx, store.Root); migrationErr != nil {
			return migrationErr
		}
	}
	if !present {
		return nil
	}
	group, err := inspectiongroup.OpenGroupWithMigration(ctx, store, supervisor.Binding(), func(checkCtx context.Context, legacy grouprecord.GroupRequestRecord) error {
		return MigrateInspectionGroup(checkCtx, store, supervisor, timeout, legacy)
	})
	if err != nil {
		return err
	}
	return group.Close()
}

func resumeInspectionSupervisorGenerationWithLock(ctx context.Context, store *taskdir.Store, supervisor *pueue.Client) error {
	pending, err := generationhistory.Pending(store.Root)
	if err != nil {
		return err
	}
	if pending {
		matches, matchErr := pueue.PrivateMigrationTargetsWithLock(store.Root, supervisor.Binding())
		if matchErr != nil {
			return matchErr
		}
		retargetable, readErr := pueue.PrivateMigrationRetargetableWithLock(store.Root)
		if readErr != nil {
			return readErr
		}
		if !matches && retargetable {
			// The group callback must append the selected proposal before the
			// private owner replaces its reversible target or stops anything.
			return nil
		}
		if err = supervisor.MigratePrivateSupervisorWithLock(ctx, store.Root); err != nil {
			return err
		}
	} else {
		prepared, prepareErr := reconcileInspectionMigrationEntryWithLock(ctx, store, supervisor)
		if prepareErr != nil {
			return prepareErr
		}
		if prepared {
			// The current head and recovery alias still own the published
			// predecessor. Let the group callback journal its edge before the
			// private owner accepts this different prepared logical target.
			return nil
		}
	}
	err = supervisorgeneration.RecoverInspectionGroupGenerationWithLock(ctx, store, supervisor, false)
	// Top-level only: wrapped or joined faults cannot lend preparation authority.
	if supervisorgeneration.IsUnpreparedInspectionMigration(err) {
		// Only explicit migration may continue into the existing callback's
		// Prepare -> private-edge verification -> Complete sequence.
		return prepareFreshInspectionMigration(ctx, store, supervisor)
	}
	return err
}

// The completed private edge does not grant inspection preparation. Restore
// only the exact published daemon through ordinary startup so its current queue
// can be observed, then apply the root-wide gate before any new group record.
func prepareFreshInspectionMigration(ctx context.Context, store *taskdir.Store, client *pueue.Client) error {
	published, found, err := bindingrecord.Read(store.Root)
	if err != nil {
		return err
	}
	if !found || published != client.Binding() {
		return fmt.Errorf("%w: fresh inspection migration is not bound to the published supervisor", taskfault.ErrIdentityMismatch)
	}
	if err = client.StartPrivate(ctx, store.Root); err != nil {
		return err
	}
	return inspectPublishedMigrationQueue(ctx, store, client)
}

// The automatic upgrade coordinator shares only observation and quiescence;
// explicit migration alone retains StartPrivate above.
func inspectPublishedMigrationQueue(ctx context.Context, store *taskdir.Store, client *pueue.Client) error {
	snapshot, err := client.Snapshot(ctx)
	if err != nil {
		return migrationfault.Group(err, "observe published supervisor queue")
	}
	return quiescence.CheckMaintenanceQuiescence(ctx, store, client.Binding(), snapshot.Jobs)
}

func reconcileInspectionMigrationEntryWithLock(ctx context.Context, store *taskdir.Store, supervisor *pueue.Client) (bool, error) {
	head, _, err := inspectiongroup.ProveGroupHead(ctx, store)
	headPresent := err == nil
	if err != nil && !task.RecordAbsent(err) {
		return false, err
	}
	published, privateFound, err := bindingrecord.Read(store.Root)
	if err != nil {
		return false, err
	}
	alias, aliasFound, err := recoveryalias.Read(store.Root)
	if err != nil {
		return false, err
	}
	if !headPresent || !privateFound || !aliasFound {
		return false, nil
	}
	candidate := supervisor.Binding()
	if supervisorref.SameSupervisorIdentity(head.Supervisor, published) &&
		supervisorref.SameSupervisorIdentity(alias, published) &&
		!supervisorref.SameSupervisorIdentity(published, candidate) {
		return true, nil
	}
	if supervisorroot.IsPrivateConfig(store.Root, head.Supervisor.ConfigPath) &&
		sameInspectionMigrationTarget(published, candidate) && !supervisorref.SameSupervisorIdentity(alias, published) {
		// The private owner validates the completed history and retires the
		// predecessor alias before unchanged inspection recovery resolves B.
		return false, supervisor.MigratePrivateSupervisorWithLock(ctx, store.Root)
	}
	return false, nil
}

func sameInspectionMigrationTarget(published, candidate supervisorref.SupervisorRef) bool {
	return supervisorref.SameSupervisorIdentity(published, candidate) &&
		published.ClientExecutable == candidate.ClientExecutable &&
		published.DaemonExecutable == candidate.DaemonExecutable &&
		published.ExecutableIdentity == candidate.ExecutableIdentity
}

func prepareInspectionGroupSupervisor(ctx context.Context, store *taskdir.Store, supervisor *pueue.Client, allowMigration bool) error {
	if !allowMigration || !supervisorroot.IsPrivateConfig(store.Root, supervisor.Binding().ConfigPath) {
		return nil
	}
	present, matches, err := inspectiongroup.GroupHeadMatchesBinding(ctx, store, supervisor.Binding())
	if err != nil {
		return err
	}
	if present && matches {
		head, _, readErr := inspectiongroup.ProveGroupHead(ctx, store)
		if readErr != nil {
			return readErr
		}
		if err := supervisor.PublishVerifiedPrivatePredecessorWithLock(ctx, store.Root, head.Supervisor); err != nil {
			return err
		}
		// A completed logical migration is the durable proof that the
		// predecessor endpoint has already been retired. Reconcile its
		// recovery alias before daemon-provenance repair so a retry cannot
		// mistake the completed transition for a fresh legacy binding.
		if err := supervisorgeneration.ClearCompletedInspectionRecovery(ctx, store, supervisor); err != nil {
			return err
		}
	}
	if !present {
		return supervisor.MigratePrivateSupervisorWithLock(ctx, store.Root)
	}
	// A stale inspection head is the authority for the legacy transition. Its
	// queue must be inspected before private migration starts a successor; the
	// migration callback performs that ordering while this supervisor remains
	// prepared but stopped.
	return nil
}

func inspectionGroupMigrationCheck(store *taskdir.Store, supervisor *pueue.Client, timeout time.Duration, allowMigration bool) func(context.Context, grouprecord.GroupRequestRecord) error {
	if !allowMigration {
		return nil
	}
	return func(ctx context.Context, legacy grouprecord.GroupRequestRecord) error {
		return MigrateInspectionGroup(ctx, store, supervisor, timeout, legacy)
	}
}

func MigrateInspectionGroup(ctx context.Context, store *taskdir.Store, supervisor *pueue.Client, timeout time.Duration, legacy grouprecord.GroupRequestRecord) error {
	successor := supervisorgeneration.InspectionGroup(store.RootID, supervisor.Binding())
	complete, err := inspectiongroup.GroupMigrationComplete(ctx, store, legacy, successor)
	if err != nil {
		return migrationfault.Group(err, "read supervisor migration journal")
	}
	if complete {
		// A visible edge is not yet a durable one: replay the completion,
		// which proves the existing marker before the migration is skipped.
		if err = inspectiongroup.CompleteGroupMigration(ctx, store, legacy, successor); err != nil {
			return migrationfault.Group(err, "prove completed supervisor migration journal")
		}
		return nil
	}
	if !supervisorroot.IsPrivateConfig(store.Root, legacy.Supervisor.ConfigPath) && supervisorroot.IsPrivateConfig(store.Root, successor.Supervisor.ConfigPath) {
		return privateadmission.HandoffExternalInspectionGroup(ctx, store, supervisor, legacy, successor)
	}
	if !supervisorroot.IsPrivateConfig(store.Root, legacy.Supervisor.ConfigPath) || !supervisorroot.IsPrivateConfig(store.Root, successor.Supervisor.ConfigPath) {
		return fmt.Errorf("%w: only Delegate private supervisors can be migrated", grouprecord.ErrGroupMigrationUnsupported)
	}
	if err = ReconcileStaleInspectionRecovery(ctx, store, supervisor, legacy); err != nil {
		return err
	}
	if err = inspectiongroup.PrepareGroupMigration(ctx, store, legacy, successor); err != nil {
		return migrationfault.Group(err, "prepare supervisor migration journal")
	}
	if err = ensureInspectionPrivateMigration(ctx, store.Root, supervisor, legacy.Supervisor, successor.Supervisor); err != nil {
		return err
	}
	if err := inspectiongroup.CompleteGroupMigration(ctx, store, legacy, successor); err != nil {
		return migrationfault.Group(err, "publish supervisor migration journal")
	}
	return nil
}

func ensureInspectionPrivateMigration(ctx context.Context, stateRoot string, supervisor *pueue.Client, predecessor, successor supervisorref.SupervisorRef) error {
	predecessor, complete, err := supervisorgeneration.PrivateMigrationPredecessorWithLock(ctx, stateRoot, predecessor, successor)
	if err != nil {
		return migrationfault.Group(err, "verify completed private supervisor migration")
	}
	if complete {
		return nil
	}
	published, err := generationhistory.EdgePublishedWithLock(ctx, stateRoot, predecessor, successor)
	if err != nil {
		return migrationfault.Group(err, "verify published private supervisor migration")
	}
	if !published {
		if err = supervisor.PublishVerifiedPrivatePredecessorWithLock(ctx, stateRoot, predecessor); err != nil {
			return migrationfault.Group(err, "preserve legacy supervisor binding")
		}
	}
	if err = supervisor.MigratePrivateSupervisorWithLock(ctx, stateRoot); err != nil {
		return migrationfault.Group(err, "migrate private supervisor with legacy inspection evidence")
	}
	_, complete, err = supervisorgeneration.PrivateMigrationPredecessorWithLock(ctx, stateRoot, predecessor, successor)
	if err != nil {
		return migrationfault.Group(err, "verify reconciled private supervisor migration")
	}
	if !complete {
		return fmt.Errorf("%w: reconciled private supervisor migration remains incomplete", grouprecord.ErrGroupMigrationRequired)
	}
	return nil
}

func ReconcileStaleInspectionRecovery(ctx context.Context, store *taskdir.Store, supervisor *pueue.Client, legacy grouprecord.GroupRequestRecord) error {
	if store == nil || supervisor == nil {
		return fmt.Errorf("%w: inspection state store or supervisor is unavailable", grouprecord.ErrGroupMigrationRequired)
	}
	saved, found, err := recoveryalias.Read(store.Root)
	if err != nil || !found {
		return err
	}
	if supervisorref.SameSupervisorIdentity(saved, legacy.Supervisor) {
		return nil
	}
	historical, err := inspectiongroup.OpenGroupHistorical(ctx, store, saved)
	if err != nil {
		return migrationfault.Group(err, "stale private supervisor recovery is not a published predecessor")
	}
	if err = historical.Close(); err != nil {
		return migrationfault.Group(err, "close stale private supervisor history")
	}
	if err = supervisor.ClearPrivateRecoveryBindingWithLock(ctx, store.Root, saved); err != nil {
		return migrationfault.Group(err, "retire stale private supervisor recovery")
	}
	return nil
}
