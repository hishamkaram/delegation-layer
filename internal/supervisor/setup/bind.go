package setup

import (
	"context"
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorconfig "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	supervisorcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/control"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/runnerrepair"
	supervisorscheduling "github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling"
	supervisorselection "github.com/hishamkaram/delegation-layer/internal/supervisor/selection"
	supervisortime "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// The caller owns admission resources carried by parent. Each control phase
// retains its existing budget while deriving from that same context.
func PrepareAdmissionSupervisorContext(parent context.Context, selection supervisorconfig.AdmissionSelection, runtime supervisorconfig.AdmissionOptions, store *taskdir.Store, requiresInspection bool, runner string, privateSupervisor bool) (*pueue.Client, error) {
	if parent == nil {
		return nil, context.Canceled
	}
	if err := parent.Err(); err != nil {
		return nil, err
	}
	var err error
	var supervisor *pueue.Client
	if privateSupervisor {
		control, cancel := supervisortime.ControlContextWithParent(parent, runtime.Control)
		owner := supervisorcontrol.ControlRuntime{Options: runtime.Control, Lookup: runtime.Lookup(), Routing: runtime.Routing}
		if selection.SavedSupervisor == nil {
			supervisor, err = owner.PreparePrivateAdmission(control, store)
		} else if selection.ContinuationSource != (infrabinding.SavedBindingSource{}) {
			supervisor, err = owner.PrepareContinuation(control, store, selection.ContinuationSource)
		} else {
			supervisor, err = owner.RecoverSaved(control, store, *selection.SavedSupervisor, selection.SavedSource)
		}
		cancel()
	} else {
		supervisor, err = BindInitialWithStartContext(parent, selection, runtime, store.Root, !requiresInspection)
	}
	if err != nil {
		return supervisor, err
	}
	if !supervisorroot.IsPrivateConfig(store.Root, supervisor.Binding().ConfigPath) {
		return supervisor, nil
	}
	if selection.SavedSupervisor != nil {
		control, cancel := supervisortime.ControlContextWithParent(parent, runtime.Control)
		err = pueue.CheckPrivateAdmissionRuntime(control, store.Root, supervisor.RuntimeBinding())
		if err == nil {
			err = supervisorscheduling.EnsureAdmissionSchedulingContext(control, store.Root, supervisor)
		}
		cancel()
		if err != nil {
			return supervisor, err
		}
	}
	queueRepairRunner, err := supervisorselection.AdmissionQueueRepairRunner(selection, runtime, runner)
	if err != nil {
		return supervisor, err
	}
	if queueRepairRunner == "" {
		return supervisor, nil
	}
	if err = ensureAdmissionRunnerRepair(parent, store, supervisor, queueRepairRunner); err != nil {
		return supervisor, fmt.Errorf("repair queued task runner paths: %w", err)
	}
	return supervisor, nil
}

func ensureAdmissionRunnerRepair(parent context.Context, store *taskdir.Store, supervisor *pueue.Client, runner string) error {
	target, err := runnerrepair.PlanQueuedRunnerRepairTarget(runner)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(parent, pueue.RunnerCommandUpgradeTimeout)
	defer cancel()
	return runnerrepair.EnsurePrivateQueuedRunnerRepairContext(ctx, store, supervisor, target)
}

func BindInitialWithStart(selection supervisorconfig.AdmissionSelection, runtime supervisorconfig.AdmissionOptions, root string, startPrivate bool) (*pueue.Client, error) {
	return BindInitialWithStartContext(context.Background(), selection, runtime, root, startPrivate)
}

func BindInitialWithStartContext(ctx context.Context, selection supervisorconfig.AdmissionSelection, runtime supervisorconfig.AdmissionOptions, root string, startPrivate bool) (*pueue.Client, error) {
	if ctx == nil {
		return nil, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if selection.SavedSupervisor != nil {
		return (supervisorcontrol.ControlRuntime{Options: runtime.Control, Lookup: runtime.Lookup(), Routing: runtime.Routing, OpenStore: runtime.OpenStore}).OpenSaved(ctx, root, *selection.SavedSupervisor, selection.SavedSource)
	}
	configPath, err := supervisorselection.ResolveInitialConfig(selection)
	if err != nil {
		return nil, err
	}
	if configPath != "" && root != "" && supervisorroot.IsPrivateConfig(root, configPath) {
		return nil, fmt.Errorf("%w: explicit supervisor config collides with the private state-rooted supervisor", queueprotocol.ErrConfiguration)
	}
	if configPath == "" {
		if root == "" {
			return nil, fmt.Errorf("%w: state root is required for the private supervisor", queueprotocol.ErrConfiguration)
		}
		// Preparing config without Start is still generation work. Both cases
		// must arrive through the same independently owned preparation.
		return BindPrivateWithContext(ctx, root, runtime)
	}
	executable, err := installation.ResolveInitialExecutable(runtime.Lookup())
	if err != nil {
		return nil, err
	}
	return pueue.Bind(ctx, executable, configPath, runtime.Control)
}

func BindPrivateWithContext(ctx context.Context, root string, runtime supervisorconfig.AdmissionOptions) (client *pueue.Client, resultErr error) {
	if ctx == nil {
		return nil, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if root == "" {
		return nil, fmt.Errorf("%w: state root is required for the private supervisor", queueprotocol.ErrConfiguration)
	}
	if runtime.OpenStore == nil {
		return nil, supervisorcontrol.ErrInfrastructureAuthorityUnavailable
	}
	operation, cancel := supervisortime.ControlContextWithParent(ctx, runtime.Control)
	defer cancel()
	store, err := runtime.OpenStore(operation, root)
	if err != nil {
		return nil, err
	}
	defer func() {
		if !taskdir.CleanupRetainsStore(resultErr, store) {
			resultErr = errors.Join(resultErr, store.Close())
		}
	}()
	return (supervisorcontrol.ControlRuntime{Options: runtime.Control, Lookup: runtime.Lookup(), Routing: runtime.Routing}).PreparePrivateAdmission(operation, store)
}
