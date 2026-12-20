package workspaceruntime

import (
	"context"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	supervisorlaunchscope "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration/launchscope"
	supervisorcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/control"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	installedrunner "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/runner"
	supervisorselection "github.com/hishamkaram/delegation-layer/internal/supervisor/selection"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func (runtime workspaceRuntime) ManagedRunner() (string, error) {
	return installedrunner.ResolveRunner("", runtime.configuration.RunnerExecutable)
}

func (runtime workspaceRuntime) PrepareManaged(ctx context.Context, store *taskdir.Store, runner string) (string, *pueue.Client, error) {
	configuration := runtime.configuration
	prepared, err := supervisorselection.PreparePrivateAdmissionExecutablesContext(ctx, supervisorconfiguration.AdmissionSelection{}, configuration, store.Root, runner)
	runner = prepared.Executable
	err = admissionfailure.WithStage(prepared.FailureStage, err)
	if err != nil {
		return "", nil, err
	}
	options := runtime.controlOptions()
	client, err := (supervisorcontrol.ControlRuntime{Options: options, Lookup: configuration.Lookup(), Routing: configuration.Routing}).PreparePrivateAdmission(ctx, store)
	return runner, client, err
}

func (runtime workspaceRuntime) OpenSaved(ctx context.Context, store *taskdir.Store, saved supervisorref.SupervisorRef, source infrabinding.SavedBindingSource) (*pueue.Client, error) {
	options := runtime.controlOptions()
	return (supervisorcontrol.ControlRuntime{Options: options, Lookup: runtime.configuration.Lookup(), Routing: runtime.configuration.Routing}).RecoverSaved(ctx, store, saved, source)
}

// controlOptions binds supervisor control to the runtime's selected scope. An
// explicit control environment, including an empty one, is kept unchanged.
func (runtime workspaceRuntime) controlOptions() pueue.Options {
	return supervisorlaunchscope.OptionsForEnvironment(runtime.configuration.Control, runtime.configuration.Environment)
}
