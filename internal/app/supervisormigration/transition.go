package supervisormigration

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	approot "github.com/hishamkaram/delegation-layer/internal/app/supervisorroot"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorbinding "github.com/hishamkaram/delegation-layer/internal/supervisor/binding"
	supervisorgroup "github.com/hishamkaram/delegation-layer/internal/supervisor/group"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"

	"github.com/hishamkaram/delegation-layer/internal/app/migrationtarget"

	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryfault"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type supervisorMigrationState struct {
	current                 *pueue.Client
	noInspectionGroup       bool
	notInitialized          bool
	externalInspectionGroup bool
	activeWork              string
}

func inspectSupervisorMigration(ctx context.Context, root string, lookup installation.ExecutableLookup, options pueue.Options, store *taskdir.Store) (state supervisorMigrationState, resultErr error) {
	state.activeWork = "none"
	initialized, err := approot.MigrationInitialized(ctx, store)
	if err != nil {
		return state, err
	}
	if !initialized {
		state.notInitialized = true
		return state, nil
	}
	observationTimeout := options.ObservationTimeout
	if observationTimeout <= 0 {
		observationTimeout = pueue.DefaultObservationTimeout
	}
	resultErr = pueue.WithBootstrapLockContext(ctx, root, func(lockedContext context.Context) error {
		return inspectSupervisorMigrationLocked(lockedContext, root, lookup, options, store, observationTimeout, &state)
	})
	return state, resultErr
}

func inspectSupervisorMigrationLocked(ctx context.Context, root string, lookup installation.ExecutableLookup, options pueue.Options, store *taskdir.Store, observationTimeout time.Duration, state *supervisorMigrationState) error {
	if err := supervisorbinding.ReconcilePublishedSupervisorWithLock(ctx, store, options, lookup, true); err != nil {
		return err
	}
	// The head selects and drives the migration, which may start a private
	// supervisor, so it is proven before any of that.
	legacy, _, journalErr := inspectiongroup.ProveGroupHead(ctx, store)
	if task.RecordAbsent(journalErr) {
		if err := inspectSupervisorWithoutGroup(ctx, root, lookup, options, state); err != nil || state.notInitialized {
			return err
		}
		return verifyCommittedPrivateSupervisor(root, state.current)
	}
	if journalErr != nil {
		return fmt.Errorf("supervisor migration journal could not be read: %w", journalErr)
	}
	state.externalInspectionGroup = !supervisorroot.IsPrivateConfig(root, legacy.Supervisor.ConfigPath)
	var current *pueue.Client
	var err error
	if state.externalInspectionGroup {
		current, err = migrationtarget.PrepareHandoffWithLock(ctx, root, lookup, options)
	} else {
		current, err = migrationtarget.PrepareInspectionWithLock(ctx, store, legacy, lookup, options)
	}
	state.current = current
	if err != nil {
		return err
	}
	if state.externalInspectionGroup {
		if err = supervisorgroup.MigrateInspectionGroup(ctx, store, current, observationTimeout, legacy); err != nil {
			return err
		}
	}
	if !state.externalInspectionGroup {
		if err = supervisorgroup.MigrateInspectionSupervisorLocked(ctx, store, current, observationTimeout); err != nil {
			return err
		}
	}
	if err = supervisorgroup.EnsureInspectionGroupLocked(ctx, store, current, observationTimeout, false); err != nil {
		return err
	}
	return verifyCommittedPrivateSupervisor(root, current)
}

func verifyCommittedPrivateSupervisor(root string, current *pueue.Client) error {
	active, found, err := bindingrecord.Read(root)
	if err != nil {
		return err
	}
	if !found || active != current.Binding() {
		return &recoveryfault.PrivateRecoveryError{ReasonCode: "transition_pending", Err: queueprotocol.ErrPrivateSupervisorMigrationRequired}
	}
	return nil
}

func inspectSupervisorWithoutGroup(ctx context.Context, root string, lookup installation.ExecutableLookup, options pueue.Options, state *supervisorMigrationState) error {
	state.noInspectionGroup = true
	if _, err := os.Stat(supervisorroot.ConfigPath(root)); errors.Is(err, os.ErrNotExist) {
		state.notInitialized = true
		return nil
	} else if err != nil {
		return fmt.Errorf("private supervisor state could not be inspected: %w", err)
	}
	current, err := supervisorMigrateWithoutInspectionGroupLocked(ctx, root, lookup, options)
	if err != nil {
		state.current = current
		return err
	}
	state.current = current
	snapshot, err := current.Snapshot(ctx)
	if err != nil {
		return fmt.Errorf("private supervisor status could not be read: %w", err)
	}
	state.activeWork = supervisormaintenance.QueueActivity(snapshot.Jobs)
	return nil
}

func supervisorMigrateWithoutInspectionGroupLocked(ctx context.Context, root string, lookup installation.ExecutableLookup, options pueue.Options) (*pueue.Client, error) {
	current, err := migrationtarget.PrepareCurrentWithLock(ctx, root, lookup, options)
	if err != nil {
		return nil, err
	}
	pending, err := generationhistory.Pending(root)
	if err != nil {
		return current, err
	}
	if !pending {
		if err = current.VerifyPrivateMigrationEndpoint(ctx, root); err != nil {
			return current, err
		}
	}
	if err = current.MigratePrivateSupervisorWithLock(ctx, root); err != nil {
		return current, err
	}
	if err = current.StartPrivate(ctx, root); err != nil {
		return current, err
	}
	return current, nil
}
