package superroute

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisorbinding "github.com/hishamkaram/delegation-layer/internal/supervisor/binding"
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	supervisorcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/control"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	supervisortaskcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/taskcontrol"
	taskobservation "github.com/hishamkaram/delegation-layer/internal/supervisor/taskcontrol/observation"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	tasksubmit "github.com/hishamkaram/delegation-layer/internal/task/submitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// SupervisorOptions holds invocation configuration. The existing supervisor
// StoreOpener is supplied by application composition for native recovery.
// Lookup locates a supervisor pair that no binding records.
type SupervisorOptions struct {
	AdmissionStore *taskdir.Store // Borrowed actual Store for mutation after passive observation.
	Options        pueue.Options
	Lookup         installation.ExecutableLookup
	OpenStore      supervisorconfiguration.StoreOpener
	Routing        supervisorconfiguration.OwnerRouting
}

func (options SupervisorOptions) SavedClient(ctx context.Context, root string, saved supervisorref.SupervisorRef, source infrabinding.SavedBindingSource) (*pueue.Client, error) {
	runtime := supervisorcontrol.ControlRuntime{Options: options.Options, Lookup: options.Lookup, Routing: options.Routing, OpenStore: options.OpenStore}
	if options.AdmissionStore != nil {
		return runtime.RecoverSaved(ctx, options.AdmissionStore, saved, source)
	}
	return runtime.OpenSaved(ctx, root, saved, source)
}

func (options SupervisorOptions) ObserveSubmittedSupervisor(ctx context.Context, store *taskdir.Store, submission *tasksubmit.SubmitRecord, meta *taskmeta.MetaRecord, runner string) (taskobservation.TaskSupervisorObservation, error) {
	source, err := supervisorbinding.NewSavedBindingSource(submission.RootID, infrabinding.SavedBindingTaskSubmission, submission.TaskID, "", submission.Supervisor)
	if err != nil {
		return taskobservation.TaskSupervisorObservation{}, err
	}
	return taskobservation.ObserveTaskSupervisorWithOptions(ctx, store, submission.Supervisor, meta, supervisortaskcontrol.TaskSupervisorObservationOptions{Control: options.Options, Lookup: options.Lookup, RunnerExecutable: runner, OpenStore: options.OpenStore, Routing: options.Routing, Source: source})
}
