package preparation

import (
	"context"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	admissioninspect "github.com/hishamkaram/delegation-layer/internal/admission/inspect"
	admissionprofile "github.com/hishamkaram/delegation-layer/internal/admission/profile"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	supervisorselection "github.com/hishamkaram/delegation-layer/internal/supervisor/selection"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func finalizeInspection(ctx context.Context, selection supervisorconfiguration.AdmissionSelection, options PreparationOptions, store *taskdir.Store, req taskspec.TaskRecord, candidate providercandidate.ProfileCandidate, supervisor *pueue.Client) (providerprofile.PreparedProfile, providercandidate.ProfileCandidate, error) {
	var err error
	candidate, err = options.Profiles.Refresh(store.Root, req, candidate)
	if err != nil {
		return providerprofile.PreparedProfile{}, providercandidate.ProfileCandidate{}, admissionfailure.WithStage("finalize-provider", err)
	}
	facts, _, err := admissioninspect.InspectProviderContext(ctx, admissioninspect.InspectionOptions{Runner: selection.Runner, DefaultRunner: options.Supervisor.RunnerExecutable, RunnerOwnership: supervisorselection.RequestedRunnerOwnership(selection), PreserveGeneration: selection.SavedSupervisor != nil, ReportStageCleanup: options.ReportStageCleanup}, store, req, candidate, supervisor, false)
	if err != nil {
		return providerprofile.PreparedProfile{}, providercandidate.ProfileCandidate{}, admissionfailure.WithStage("inspect-provider", err)
	}
	// The inspection worker reconstructs the candidate when it actually runs.
	// Refresh once more after its proof is complete so finalization uses the
	// current installed provider. The proof may come from a completed journal
	// reused across a provider-only change, so its facts are projected onto
	// that provider in memory; the capability contract stays bound by replay.
	candidate, err = options.Profiles.Refresh(store.Root, req, candidate)
	if err != nil {
		return providerprofile.PreparedProfile{}, providercandidate.ProfileCandidate{}, admissionfailure.WithStage("finalize-provider", err)
	}
	profile, err := admissionprofile.FinalizeSavedFacts(candidate, req, facts)
	if err != nil {
		return providerprofile.PreparedProfile{}, providercandidate.ProfileCandidate{}, admissionfailure.WithStage("finalize-provider", err)
	}
	// The operation deadline bounds provider work and its evidence. Once that
	// evidence is timely and the provider identity is refreshed above, local
	// task creation must not race the already-expired provider clock.
	return profile, candidate, nil
}
