package existingtask

import (
	"context"

	supervisorenv "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration/environment"
	supervisorlaunchscope "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration/launchscope"
	supervisorretry "github.com/hishamkaram/delegation-layer/internal/supervisor/retry"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/tasksubmit"
)

// retryExistingTask resubmits an unstarted task in its own saved launch scope,
// selected over the caller's scope. Supervisor control keeps the caller's
// environment; maintenance started by the retry uses the selected scope.
func retryExistingTask(ctx context.Context, options ExistingTaskOptions, store *taskdir.Store, td *taskdir.TaskDir, oldReq *taskspec.TaskRecord, oldMeta *taskmeta.MetaRecord, startExists bool, result ExistingTaskResult) ExistingTaskResult {
	if startExists {
		return existingFailure(result, ExistingStarted, task.ErrAlreadyStarted)
	}
	caller := options.Creation.Admission.Profiles.Environment()
	profiles, selectErr := options.Creation.Admission.Profiles.ForRecord(oldMeta.Environment, oldMeta.EnvironmentRecorded)
	if selectErr != nil {
		return existingFailure(result, ExistingEnvironment, selectErr)
	}
	options.Creation.Admission.Supervisor = supervisorlaunchscope.AdmissionOptionsForScope(options.Creation.Admission.Supervisor, caller, profiles.Environment())
	supervisorOptions := options.Creation.Admission.Supervisor.Control
	profile, profileErr := profiles.MatchContext(ctx, store.Root, *oldReq, *oldMeta)
	if profileErr != nil {
		return existingFailure(result, ExistingProfile, profileErr)
	}
	selection, allowManagedRunnerUpgrade, runnerErr := supervisorretry.RefreshManagedRetryRunnerContext(ctx, options.Selection, options.Creation.Admission.Supervisor.RunnerExecutable, store.Root, td, oldMeta)
	if runnerErr != nil {
		return existingFailure(result, ExistingRunnerRefresh, runnerErr)
	}
	options.Selection = selection
	submissionOptions := existingSubmissionOptions(options, supervisorenv.OptionsWithEnvironment(supervisorOptions, profile.Plan.Environment))
	submissionOptions.Supervisor.AdmissionStore = store
	submitted := tasksubmit.SubmitSavedContext(ctx, td, oldReq, oldMeta, oldMeta.SupervisorConfig, submissionOptions, store.Root, allowManagedRunnerUpgrade)
	result.Submission = &submitted
	result.Retried = true
	return result
}
