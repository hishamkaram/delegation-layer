package observation

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	configenv "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration/environment"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/runnerrepair"
	supervisortaskcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/taskcontrol"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/taskcontrol/deferral"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/taskcontrol/internal/maintenanceeligibility"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/taskcontrol/internal/savedtask"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/taskcontrol/internal/taskrunner"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/taskcontrol/internal/warmclient"
	taskpreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/taskcontrol/preparation"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// ObserveTaskSupervisorWithOptions keeps the warm ready prefix
// observational. Any nonnil Client is caller-owned, including beside an error.
func ObserveTaskSupervisorWithOptions(ctx context.Context, store *taskdir.Store, binding supervisorref.SupervisorRef, meta *taskmeta.MetaRecord, options supervisortaskcontrol.TaskSupervisorObservationOptions) (result TaskSupervisorObservation, resultErr error) {
	if store == nil || meta == nil || !supervisorroot.IsPrivateConfig(store.Root, binding.ConfigPath) {
		return TaskSupervisorObservation{}, nil
	}
	if ctx == nil {
		return TaskSupervisorObservation{}, context.Canceled
	}
	ctx, cancel := context.WithTimeout(ctx, pueue.RunnerCommandUpgradeTimeout)
	defer cancel()
	if _, err := store.PinRootContext(ctx); err != nil {
		return TaskSupervisorObservation{}, err
	}
	control := configenv.OptionsWithEnvironment(options.Control, meta.Environment)
	ready, err := probeReadyTaskSupervisor(ctx, store, binding, control, options.RunnerExecutable)
	if err != nil {
		return TaskSupervisorObservation{}, err
	}
	if ready != nil {
		if _, pinErr := store.PinRootContext(ctx); pinErr != nil {
			return TaskSupervisorObservation{}, privateadmission.ClosePrivateAdmissionTransition(ready, pinErr)
		}
		return TaskSupervisorObservation{Client: ready}, nil
	}
	return observeTaskSupervisorRepair(ctx, store, binding, meta, options)
}

func probeReadyTaskSupervisor(ctx context.Context, store *taskdir.Store, binding supervisorref.SupervisorRef, control pueue.Options, runnerExecutable string) (*pueue.Client, error) {
	client, err := warmclient.Probe(ctx, store, control)
	if err != nil || client == nil {
		return client, err
	}
	target, err := runnerrepair.PlanQueuedRunnerRepairTarget(runnerExecutable)
	if err != nil {
		return nil, privateadmission.ClosePrivateAdmissionTransition(client, err)
	}
	current, err := runnerrepair.ObserveReceipt(ctx, store, client, target)
	if err != nil {
		return nil, privateadmission.ClosePrivateAdmissionTransition(client, err)
	}
	if !current {
		return nil, client.Close()
	}
	if err = client.ScopePrivateTask(ctx, store.Root, binding); err != nil {
		return nil, privateadmission.ClosePrivateAdmissionTransition(client, err)
	}
	return client, nil
}

func observeTaskSupervisorRepair(ctx context.Context, store *taskdir.Store, binding supervisorref.SupervisorRef, meta *taskmeta.MetaRecord, configuration supervisortaskcontrol.TaskSupervisorObservationOptions) (TaskSupervisorObservation, error) {
	if store == nil || meta == nil || !supervisorroot.IsPrivateConfig(store.Root, binding.ConfigPath) {
		return TaskSupervisorObservation{}, nil
	}
	if ctx == nil {
		return TaskSupervisorObservation{}, context.Canceled
	}
	ctx, cancel := context.WithTimeout(ctx, pueue.RunnerCommandUpgradeTimeout)
	defer cancel()
	options := configenv.OptionsWithEnvironment(configuration.Control, meta.Environment)
	client, err := warmclient.Probe(ctx, store, options)
	if err != nil {
		return TaskSupervisorObservation{}, err
	}
	if client != nil {
		client, err = taskrunner.PrepareWarm(ctx, store, client, binding, configuration.RunnerExecutable)
	} else {
		observed, complete, completeErr := recoverTaskObservationSupervisor(ctx, store, binding, meta, configuration)
		if completeErr != nil {
			return TaskSupervisorObservation{}, completeErr
		}
		if !complete {
			return TaskSupervisorObservation{Client: observed, MaintenanceDeferred: true}, nil
		}
		if closeErr := observed.Close(); closeErr != nil {
			return TaskSupervisorObservation{}, closeErr
		}
		client, err = taskpreparation.PrepareTaskSupervisorWithRouting(ctx, store, binding, meta, configuration)
	}
	if client != nil && err == nil {
		return TaskSupervisorObservation{Client: client}, nil
	}
	if err != nil && !deferral.TaskMaintenanceCompletionRefused(err) {
		return TaskSupervisorObservation{}, err
	}
	// A readiness result never authorizes the later repair. If migration won
	// its EX lease first, recover the saved task afresh instead of accepting
	// the old client or treating the refused repair as a successful mutation.
	observed, observeErr := recoverObservedTaskReadClient(ctx, store, binding, meta, configuration)
	if observeErr != nil {
		return TaskSupervisorObservation{}, errors.Join(err, privateadmission.ClosePrivateAdmissionTransition(observed, observeErr))
	}
	return TaskSupervisorObservation{Client: observed, MaintenanceDeferred: true, MaintenanceError: err}, nil
}

func recoverTaskObservationSupervisor(ctx context.Context, store *taskdir.Store, saved supervisorref.SupervisorRef, meta *taskmeta.MetaRecord, configuration supervisortaskcontrol.TaskSupervisorObservationOptions) (*pueue.Client, bool, error) {
	client, err := recoverObservedTaskReadClient(ctx, store, saved, meta, configuration)
	if err != nil {
		return nil, false, privateadmission.ClosePrivateAdmissionTransition(client, err)
	}
	complete, err := maintenanceeligibility.Check(ctx, store.Root, client.RuntimeBinding())
	if err != nil {
		return nil, false, privateadmission.ClosePrivateAdmissionTransition(client, err)
	}
	return client, complete, nil
}

func recoverObservedTaskReadClient(ctx context.Context, store *taskdir.Store, binding supervisorref.SupervisorRef, meta *taskmeta.MetaRecord, configuration supervisortaskcontrol.TaskSupervisorObservationOptions) (*pueue.Client, error) {
	runtime, source, err := savedtask.Configuration(meta, configuration)
	if err != nil {
		return nil, err
	}
	return runtime.RecoverSavedTaskObservation(ctx, store, binding, source)
}
