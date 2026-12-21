package selection

import (
	"context"

	supervisorconfig "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
)

func PrepareAdmissionExecutables(selection supervisorconfig.AdmissionSelection, runtime supervisorconfig.AdmissionOptions, root string) (supervisorconfig.RunnerPreparation, error) {
	return PrepareAdmissionExecutablesContext(context.Background(), selection, runtime, root)
}

func PrepareAdmissionExecutablesContext(ctx context.Context, selection supervisorconfig.AdmissionSelection, runtime supervisorconfig.AdmissionOptions, root string) (supervisorconfig.RunnerPreparation, error) {
	if ctx == nil {
		return supervisorconfig.RunnerPreparation{}, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return supervisorconfig.RunnerPreparation{}, err
	}
	runnerOwnership := RequestedRunnerOwnership(selection)
	privateSupervisor, err := AdmissionUsesPrivateSupervisor(selection, root)
	if err != nil {
		return supervisorconfig.RunnerPreparation{FailureStage: "prepare-supervisor-executables"}, err
	}
	runner, err := ResolveAdmissionRunner(selection.Runner, runnerOwnership, runtime)
	if err != nil {
		return supervisorconfig.RunnerPreparation{FailureStage: "resolve-runner"}, err
	}
	if !privateSupervisor {
		return supervisorconfig.RunnerPreparation{Executable: runner}, nil
	}
	return PreparePrivateAdmissionExecutablesContext(ctx, selection, runtime, root, runner)
}

func PreparePrivateAdmissionExecutablesContext(ctx context.Context, selection supervisorconfig.AdmissionSelection, runtime supervisorconfig.AdmissionOptions, root, runner string) (supervisorconfig.RunnerPreparation, error) {
	if ctx == nil {
		return supervisorconfig.RunnerPreparation{}, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return supervisorconfig.RunnerPreparation{}, err
	}
	if _, _, err := AdmissionSupervisorExecutablePair(selection, root, runtime); err != nil {
		return supervisorconfig.RunnerPreparation{FailureStage: "prepare-supervisor-executables"}, err
	}
	return supervisorconfig.RunnerPreparation{Executable: runner}, nil
}
