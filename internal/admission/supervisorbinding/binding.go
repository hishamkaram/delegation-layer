package supervisorbinding

import (
	"context"
	"errors"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorbinding "github.com/hishamkaram/delegation-layer/internal/supervisor/binding"
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	supervisorselection "github.com/hishamkaram/delegation-layer/internal/supervisor/selection"
	supervisorsetup "github.com/hishamkaram/delegation-layer/internal/supervisor/setup"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Resolve(ctx context.Context, selection supervisorconfiguration.AdmissionSelection, store *taskdir.Store, taskID string) (supervisorconfiguration.AdmissionSelection, error) {
	if ctx == nil {
		return selection, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return selection, err
	}
	if selection.SavedSupervisor == nil || selection.SavedSource != (infrabinding.SavedBindingSource{}) || selection.ContinuationSource != (infrabinding.SavedBindingSource{}) || !supervisorroot.IsPrivateConfig(store.Root, selection.SavedSupervisor.ConfigPath) {
		return selection, nil
	}
	source, err := admissionSavedSource(store, taskID, *selection.SavedSupervisor)
	if err != nil {
		return selection, admissionfailure.WithStage("prepare-supervisor-options", err)
	}
	selection.SavedSource = source
	return selection, nil
}

func PrepareContext(ctx context.Context, selection supervisorconfiguration.AdmissionSelection, configuration supervisorconfiguration.AdmissionOptions, store *taskdir.Store, candidate providercandidate.ProfileCandidate, runner string) (*pueue.Client, error) {
	options, err := SupervisorOptionsForCandidate(configuration.Control, candidate)
	if err != nil {
		return nil, admissionfailure.WithStage("prepare-supervisor-options", err)
	}
	private, err := supervisorselection.AdmissionUsesPrivateSupervisor(selection, store.Root)
	if err != nil {
		return nil, admissionfailure.WithStage("prepare-supervisor-options", err)
	}
	configuration.Control = options
	client, err := supervisorsetup.PrepareAdmissionSupervisorContext(ctx, selection, configuration, store, candidate.Inspection != nil, runner, private)
	if err != nil {
		return client, admissionfailure.WithStage("start-supervisor", err)
	}
	return client, nil
}

func admissionSavedSource(store *taskdir.Store, taskID string, binding supervisorref.SupervisorRef) (source infrabinding.SavedBindingSource, resultErr error) {
	td, err := store.OpenTask(taskID)
	if err != nil {
		return source, err
	}
	defer func() { resultErr = errors.Join(resultErr, td.Close()) }()
	_, meta, _, _, err := td.PreparedIdentity()
	if err != nil {
		return source, err
	}
	source, err = supervisorbinding.NewSavedBindingSource(meta.RootID, infrabinding.SavedBindingTaskMetadata, td.TaskID, "", meta.SupervisorConfig)
	if err != nil {
		return source, err
	}
	return source, source.ValidateBinding(binding)
}
