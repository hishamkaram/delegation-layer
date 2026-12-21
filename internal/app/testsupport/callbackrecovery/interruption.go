package callbackrecovery

import (
	"context"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/generationguard"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryalias"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// PublishBeforeAliasCleanup interrupts private publication at the retained alias.
// The app prepares its selected client through its ordinary installed lookup.
func PublishBeforeAliasCleanup(t *testing.T, owner *componentfixture.Owner, store *taskdir.Store, setup pueue.Options, legacy grouprecord.GroupRequestRecord, prepare func(pueue.Options) (supervisorref.SupervisorRef, *pueue.Client)) supervisorref.SupervisorRef {
	t.Helper()
	cleanupFault := errors.New("injected callback alias retirement fault")
	var selected supervisorref.SupervisorRef
	options := owner.SetupOptions(setup)
	options.PrivateGenerationGuard = generationguard.Commit(func(ctx context.Context, root string, commit func() error) error {
		published, found, err := bindingrecord.Read(root)
		if err != nil {
			return err
		}
		pending, err := generationhistory.Pending(root)
		if err != nil {
			return err
		}
		aliasPresent, err := recoveryalias.Present(root)
		if err != nil {
			return err
		}
		if found && published == selected && !pending && aliasPresent {
			return cleanupFault
		}
		return owner.GuardPrivateGenerationCommit(ctx, root, commit)
	})

	var current *pueue.Client
	selected, current = prepare(options)
	before := len(owner.DaemonWaits())
	err := pueue.WithBootstrapLockContext(t.Context(), store.Root, func(ctx context.Context) error {
		successor := supervisorgeneration.InspectionGroup(store.RootID, selected)
		if prepareErr := inspectiongroup.PrepareGroupMigration(ctx, store, legacy, successor); prepareErr != nil {
			return prepareErr
		}
		return current.MigratePrivateSupervisorWithLock(ctx, store.Root)
	})
	owner.OwnClient(current, err)
	owner.OwnDaemonClients(current, before)
	if !errors.Is(err, cleanupFault) {
		t.Fatalf("fixture did not reach actual post-publication alias retirement: %v", err)
	}
	if pending, pendingErr := generationhistory.Pending(store.Root); pendingErr != nil || pending {
		t.Fatalf("published fixture still has private intent: pending=%t err=%v", pending, pendingErr)
	}
	if pending, pendingErr := inspectiongroup.GroupMigrationPending(t.Context(), store); pendingErr != nil || !pending {
		t.Fatalf("published fixture lost the original pending group edge: pending=%t err=%v", pending, pendingErr)
	}
	return selected
}
