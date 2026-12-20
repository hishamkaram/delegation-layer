package preparation

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	configenv "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration/environment"
	supervisorcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/control"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"
	supervisorscheduling "github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling"
	supervisortaskcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/taskcontrol"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/taskcontrol/internal/maintenanceeligibility"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/taskcontrol/internal/savedtask"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/taskcontrol/internal/taskrunner"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/taskcontrol/internal/warmclient"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func PrepareTaskSupervisorWithRouting(ctx context.Context, store *taskdir.Store, binding supervisorref.SupervisorRef, meta *taskmeta.MetaRecord, configuration supervisortaskcontrol.TaskSupervisorObservationOptions) (*pueue.Client, error) {
	if store == nil || meta == nil || !supervisorroot.IsPrivateConfig(store.Root, binding.ConfigPath) {
		return nil, nil
	}
	if ctx == nil {
		return nil, context.Canceled
	}
	ctx, cancel := context.WithTimeout(ctx, pueue.RunnerCommandUpgradeTimeout)
	defer cancel()
	pin, err := store.PinRootContext(ctx)
	if err != nil {
		return nil, err
	}
	control := configenv.OptionsWithEnvironment(configuration.Control, meta.Environment)
	client, err := warmclient.Probe(ctx, store, control)
	if err != nil {
		return nil, err
	}
	if client != nil {
		if err = supervisorcontrol.CheckInfrastructureTarget(ctx, store, pin); err == nil {
			err = client.ScopePrivateTask(ctx, store.Root, binding)
		}
	} else {
		client, err = recoverObservedTaskClient(ctx, store, binding, meta, configuration)
	}
	if err != nil {
		return nil, privateadmission.ClosePrivateAdmissionTransition(client, err)
	}
	complete, err := maintenanceeligibility.Check(ctx, store.Root, client.RuntimeBinding())
	if err != nil || !complete {
		return nil, privateadmission.ClosePrivateAdmissionTransition(client, err)
	}
	if err = supervisorscheduling.EnsureAdmissionSchedulingContext(ctx, store.Root, client); err != nil {
		return nil, privateadmission.ClosePrivateAdmissionTransition(client, err)
	}
	return taskrunner.Repair(ctx, store, client, configuration.RunnerExecutable)
}

func recoverObservedTaskClient(ctx context.Context, store *taskdir.Store, binding supervisorref.SupervisorRef, meta *taskmeta.MetaRecord, configuration supervisortaskcontrol.TaskSupervisorObservationOptions) (*pueue.Client, error) {
	runtime, source, err := savedtask.Configuration(meta, configuration)
	if err != nil {
		return nil, err
	}
	return runtime.RecoverSaved(ctx, store, binding, source)
}
