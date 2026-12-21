package generation

import (
	"context"
	"errors"
	"fmt"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/migrationfault"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Private completion and inspection preparation have different owners. Only the
// explicit migration coordinator may use this exact result to begin the existing
// fresh preparation path; admission and continuation must retain the refusal.
type unpreparedInspectionMigrationError struct{}

func (*unpreparedInspectionMigrationError) Error() string {
	return grouprecord.ErrGroupMigrationRequired.Error() + ": inspection edge has not been prepared"
}

func (*unpreparedInspectionMigrationError) Unwrap() error {
	return grouprecord.ErrGroupMigrationRequired
}

func (*unpreparedInspectionMigrationError) unpreparedInspectionMigration() {}

// IsUnpreparedInspectionMigration recognizes only the direct recovery result.
// A wrapped or joined failure cannot authorize a fresh preparation.
func IsUnpreparedInspectionMigration(err error) bool {
	_, unprepared := err.(interface{ unpreparedInspectionMigration() })
	return unprepared
}

// CompletePendingGroupMigrationWithLock publishes only the exact pending
// inspection edge after Pueue proves that the same private edge is complete.
// The caller owns the state-root bootstrap lock throughout this operation.
func CompletePendingGroupMigrationWithLock(ctx context.Context, store *taskdir.Store, resolution Generation) error {
	if !resolution.GroupCleanupDue {
		return nil
	}
	successor := InspectionGroup(store.RootID, resolution.Active)
	_, complete, err := PrivateMigrationPredecessorWithLock(
		ctx,
		store.Root,
		resolution.GroupHead.Supervisor,
		resolution.Active,
	)
	if err != nil {
		return migrationfault.Group(err, "verify completed private supervisor edge")
	}
	if !complete {
		return fmt.Errorf("%w: private supervisor edge is not complete", grouprecord.ErrGroupMigrationRequired)
	}
	completed, err := inspectiongroup.GroupMigrationComplete(ctx, store, resolution.GroupHead, successor)
	if err != nil {
		return migrationfault.Group(err, "read completed inspection edge")
	}
	if completed {
		// A visible edge is not yet a durable one: replay the completion,
		// which proves the existing marker before reporting it.
		if err = inspectiongroup.CompleteGroupMigration(ctx, store, resolution.GroupHead, successor); err != nil {
			return migrationfault.Group(err, "prove completed inspection group edge")
		}
		return nil
	}
	head, migrated, err := inspectiongroup.ProveGroupHead(ctx, store)
	if err != nil {
		return err
	}
	if head != resolution.GroupHead {
		return fmt.Errorf("%w: inspection head changed before edge recovery (completed chain: %t)", task.ErrEvidenceFault, migrated)
	}
	proposals, err := inspectiongroup.ProveGroupMigrationSuccessorsOf(ctx, store, head)
	if err != nil {
		return err
	}
	for _, proposal := range proposals {
		// Preparation records bind the complete reference, including the pair.
		// Other validated proposals remain immutable audit state; only explicit
		// migration may request this selected target as a new alternate.
		if proposal == successor.Supervisor {
			if err = inspectiongroup.CompleteGroupMigration(ctx, store, resolution.GroupHead, successor); err != nil {
				return migrationfault.Group(err, "publish exact inspection group edge")
			}
			return nil
		}
	}
	return &unpreparedInspectionMigrationError{}
}

// An inspection head retains immutable launch provenance across same-logical
// private upgrades. The canonical successor resolver selects the actual
// predecessor or proves the completed target; the head need not name the
// immediately preceding private history edge.
func PrivateMigrationPredecessorWithLock(ctx context.Context, root string, predecessor, successor supervisorref.SupervisorRef) (supervisorref.SupervisorRef, bool, error) {
	if supervisorref.SameSupervisorIdentity(predecessor, successor) {
		complete, err := generationhistory.EdgeCompleteWithLock(ctx, root, predecessor, successor)
		return predecessor, complete, err
	}
	current, found, err := generationhistory.ResolveWithLock(ctx, root, predecessor)
	if prooferr.DecisionIs(err, queueprotocol.ErrPrivateSupervisorMigrationRequired) {
		return predecessor, false, nil // The existing private protocol owns resumption.
	}
	if err != nil || !found {
		return predecessor, false, err
	}
	if current == successor {
		return predecessor, true, nil
	}
	if supervisorref.SameSupervisorIdentity(current, predecessor) {
		return current, false, nil
	}
	return supervisorref.SupervisorRef{}, false, fmt.Errorf("%w: prepared target is not the active inspection successor", grouprecord.ErrGroupMigrationRequired)
}

// RecoverInspectionGroupGenerationWithLock finishes the exact group edge under the caller's bootstrap lock.
func RecoverInspectionGroupGenerationWithLock(ctx context.Context, store *taskdir.Store, supervisor *pueue.Client, requireActiveClient bool) error {
	if store == nil || supervisor == nil {
		return errors.New("missing private inspection supervisor")
	}
	resolution, err := ProveGenerationWithLock(ctx, store, supervisor.Binding())
	if prooferr.DecisionIs(err, queueprotocol.ErrPrivateSupervisorMigrationRequired) {
		// A completed group head may request retirement of a recovery alias, but
		// it does not select the generation. Canonical alias retirement proves
		// the published current binding and exact private history before removal;
		// only then can the canonical resolver be retried.
		if cleanupErr := ClearCompletedInspectionRecovery(ctx, store, supervisor); cleanupErr != nil {
			return cleanupErr
		}
		resolution, err = ProveGenerationWithLock(ctx, store, supervisor.Binding())
	}
	if err != nil {
		return err
	}
	if requireActiveClient && resolution.PrivateAuthority && resolution.Active != supervisor.Binding() {
		return fmt.Errorf("%w: inspection client is not bound to the active private generation", grouprecord.ErrGroupMigrationRequired)
	}
	return CompletePendingGroupMigrationWithLock(ctx, store, resolution)
}

// ClearCompletedInspectionRecovery retires only a proven completed recovery alias.
func ClearCompletedInspectionRecovery(ctx context.Context, store *taskdir.Store, supervisor *pueue.Client) error {
	if store == nil || supervisor == nil || !supervisorroot.IsPrivateConfig(store.Root, supervisor.Binding().ConfigPath) {
		return nil
	}
	head, migrated, err := inspectiongroup.ProveGroupHead(ctx, store)
	if task.RecordAbsent(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !migrated || !supervisorref.SameSupervisorIdentity(head.Supervisor, supervisor.Binding()) {
		return nil
	}
	return supervisor.RetirePrivateRecoveryBindingContext(ctx, store.Root, supervisor.Binding())
}
