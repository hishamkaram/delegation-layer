package tasksubmit

import (
	"context"

	admissionsubmission "github.com/hishamkaram/delegation-layer/internal/admission/submission"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisorbinding "github.com/hishamkaram/delegation-layer/internal/supervisor/binding"
	supervisorclient "github.com/hishamkaram/delegation-layer/internal/supervisor/client"
	supervisorenv "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration/environment"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	installedtaskrunner "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/taskrunner"
	supervisorprivateadmission "github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/submissionresult"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/submitcommit"
)

func SubmitSaved(td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, supervisor supervisorref.SupervisorRef, options SubmissionOptions, recoveryRoot string, allowManagedRunnerUpgrade bool) (result submissionresult.SubmissionResult) {
	return SubmitSavedContext(context.Background(), td, req, meta, supervisor, options, recoveryRoot, allowManagedRunnerUpgrade)
}

func SubmitSavedContext(ctx context.Context, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, supervisor supervisorref.SupervisorRef, options SubmissionOptions, recoveryRoot string, allowManagedRunnerUpgrade bool) (result submissionresult.SubmissionResult) {
	if err := td.RequireTaskLaunchPermissionContext(ctx); err != nil {
		return submissionresult.Failed(submissionresult.SubmissionPermit, err)
	}

	supervisorOptions := options.Supervisor.Options
	if meta != nil {
		supervisorOptions = supervisorenv.OptionsWithEnvironment(supervisorOptions, meta.Environment)
	}
	var source infrabinding.SavedBindingSource
	if meta != nil {
		var err error
		source, err = supervisorbinding.NewSavedBindingSource(req.RootID, infrabinding.SavedBindingTaskMetadata, td.TaskID, "", meta.SupervisorConfig)
		if err != nil {
			return submissionresult.Failed(submissionresult.SubmissionClient, err)
		}
	}
	options.Supervisor.Options = supervisorOptions
	client, err := options.Supervisor.SavedClient(ctx, recoveryRoot, supervisor, source)
	if err != nil {
		return submissionresult.Failed(submissionresult.SubmissionClient, supervisorprivateadmission.ClosePrivateAdmissionTransition(client, err))
	}
	defer func() { supervisorclient.CloseMaintenance(client, result.Err()) }()
	runner, err := installedtaskrunner.ResolveTaskRunner(options.RequestedRunner, options.DefaultRunner, meta)
	if err != nil {
		return submissionresult.Failed(submissionresult.SubmissionRunner, err)
	}
	if allowManagedRunnerUpgrade {
		err = admissionsubmission.ValidateManagedRetrySubmissionRunnerContext(ctx, options.OpenValidationStore, td, req, meta, runner, options.DefaultRunner)
	} else {
		err = admissionsubmission.ValidateSubmissionRunnerContext(ctx, options.OpenValidationStore, td, req, meta, runner, options.DefaultRunner)
	}
	if err != nil {
		return submissionresult.Failed(submissionresult.SubmissionRunnerValidation, err)
	}
	if req.PriorSession != nil {
		if err = td.ClaimSessionContext(ctx, req.Provider, req.PriorSession.ConversationID); err != nil {
			return submissionresult.Failed(submissionresult.SubmissionSession, err)
		}
	}
	reservation, err := td.ReserveSubmissionContext(ctx, supervisor)
	if err != nil {
		return submissionresult.Failed(submissionresult.SubmissionPermit, err)
	}
	defer func() { result.PermitReleaseError = reservation.Release() }()
	return submitcommit.SubmitWithClientContext(ctx, td, req, meta, client, runner, reservation)
}

func SubmitWithProfile(td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, client *pueue.Client, profile providerprofile.PreparedProfile, options SubmissionOptions) (result submissionresult.SubmissionResult) {
	return SubmitWithProfileContext(context.Background(), td, req, meta, client, profile, options)
}

func SubmitWithProfileContext(ctx context.Context, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, client *pueue.Client, profile providerprofile.PreparedProfile, options SubmissionOptions) (result submissionresult.SubmissionResult) {
	if err := td.RequireTaskLaunchPermissionContext(ctx); err != nil {
		return submissionresult.Failed(submissionresult.SubmissionPermit, err)
	}

	defer func() { result.TaskCloseError = td.Close() }()
	if err := profile.ValidateAdmission(*req); err != nil {
		return submissionresult.Failed(submissionresult.SubmissionProfile, err)
	}
	runner, err := installedtaskrunner.ResolveTaskRunner(options.RequestedRunner, options.DefaultRunner, meta)
	if err != nil {
		return submissionresult.Failed(submissionresult.SubmissionRunner, err)
	}
	if err = options.validateNewSubmissionRunner(ctx, td, req, meta, runner); err != nil {
		return submissionresult.Failed(submissionresult.SubmissionRunnerValidation, err)
	}
	if req.PriorSession != nil {
		if err = td.ClaimSessionContext(ctx, req.Provider, req.PriorSession.ConversationID); err != nil {
			return submissionresult.Failed(submissionresult.SubmissionSession, err)
		}
	}
	reservation, err := td.ReserveSubmissionContext(ctx, client.Binding())
	if err != nil {
		return submissionresult.Failed(submissionresult.SubmissionPermit, err)
	}
	defer func() { result.PermitReleaseError = reservation.Release() }()
	return submitcommit.SubmitWithClientContext(ctx, td, req, meta, client, runner, reservation)
}

// validateNewSubmissionRunner borrows the open admission store when
// composition supplies a root observer; otherwise validation opens and closes
// its own store.
func (options SubmissionOptions) validateNewSubmissionRunner(ctx context.Context, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, runner string) error {
	if options.Supervisor.AdmissionStore != nil && options.ObserveValidationRoot != nil {
		return admissionsubmission.ValidateBorrowedSubmissionRunnerContext(ctx, options.Supervisor.AdmissionStore, options.ObserveValidationRoot, td, req, meta, runner, options.DefaultRunner)
	}
	return admissionsubmission.ValidateSubmissionRunnerContext(ctx, options.OpenValidationStore, td, req, meta, runner, options.DefaultRunner)
}
