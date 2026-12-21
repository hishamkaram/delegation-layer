package preparation

import (
	"context"

	admissioncapability "github.com/hishamkaram/delegation-layer/internal/admission/capability"
	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	admissionprofile "github.com/hishamkaram/delegation-layer/internal/admission/profile"
	"github.com/hishamkaram/delegation-layer/internal/admission/supervisorbinding"
	supervisorclient "github.com/hishamkaram/delegation-layer/internal/supervisor/client"
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	supervisorlaunchscope "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration/launchscope"
	maintenanceretry "github.com/hishamkaram/delegation-layer/internal/supervisor/queuemaintenance/retry"
	supervisorselection "github.com/hishamkaram/delegation-layer/internal/supervisor/selection"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Prepare(selection supervisorconfiguration.AdmissionSelection, options PreparationOptions, store *taskdir.Store, req taskspec.TaskRecord) (prepared PreparedAdmission, resultErr error) {
	return PrepareContext(context.Background(), selection, options, store, req)
}

func PrepareContext(ctx context.Context, selection supervisorconfiguration.AdmissionSelection, options PreparationOptions, store *taskdir.Store, req taskspec.TaskRecord) (prepared PreparedAdmission, resultErr error) {
	selection, err := supervisorbinding.Resolve(ctx, selection, store, req.TaskID)
	if err != nil {
		return PreparedAdmission{}, err
	}
	var supervisorOwner *supervisorclient.ClientOwner
	defer func() {
		if resultErr != nil {
			supervisorclient.CloseOwnerMaintenance(supervisorOwner, resultErr)
		}
	}()
	// Bind captured control before merging the selected provider scope. An
	// uncaptured composition keeps pueue's standalone default.
	if options.Supervisor.Environment != nil {
		options.Supervisor.Control = supervisorlaunchscope.OptionsForEnvironment(options.Supervisor.Control, options.Supervisor.Environment)
	}
	candidate, err := options.Profiles.Prepare(store.Root, req)
	if err != nil {
		return PreparedAdmission{}, admissionfailure.WithStage("prepare-provider", err)
	}
	runnerOwnership := supervisorselection.RequestedRunnerOwnership(selection)
	deferRuntime := runnerOwnership == taskmeta.RunnerOwnershipManaged && candidate.Admit != nil
	profile, err := admissionprofile.ProfileForAdmission(candidate, req, deferRuntime)
	if err != nil {
		return PreparedAdmission{}, admissionfailure.WithStage("finalize-provider", err)
	}
	selection.RunnerOwnership = runnerOwnership
	runnerPreparation, err := supervisorselection.PrepareAdmissionExecutablesContext(ctx, selection, options.Supervisor, store.Root)
	if err != nil {
		return PreparedAdmission{}, admissionfailure.WithStage(runnerPreparation.FailureStage, err)
	}
	runner := runnerPreparation.Executable
	selection.Runner = runner
	supervisorOwner, err = supervisorclient.AcquireClient(supervisorbinding.PrepareContext(ctx, selection, options.Supervisor, store, candidate, runner))
	if err != nil {
		return PreparedAdmission{}, err
	}
	supervisor := supervisorOwner.Client()
	prepared = PreparedAdmission{Profile: profile, Supervisor: supervisor, RunnerExecutable: runner, RunnerOwnership: runnerOwnership}
	if candidate.Inspection != nil && !deferRuntime {
		prepared.Profile, candidate, err = finalizeInspection(ctx, selection, options, store, req, candidate, supervisor)
		if err != nil {
			return PreparedAdmission{}, err
		}
	}
	maintenanceretry.ResumeRetainedQueueMaintenanceContext(ctx, store.Root, supervisor)
	prepared.Capability, err = admissioncapability.Observe(options.DescribeProvider, req, candidate, prepared.Profile)
	if err != nil {
		return PreparedAdmission{}, err
	}
	if err = prepared.Profile.ValidateStatePlacement(store.Root); err != nil {
		return PreparedAdmission{}, admissionfailure.WithStage("validate-state-placement", err)
	}
	supervisorOwner.Release()
	return prepared, nil
}
