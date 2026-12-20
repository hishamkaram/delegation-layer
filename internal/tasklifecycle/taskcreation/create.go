package taskcreation

import (
	"context"
	"errors"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	admissionpreparation "github.com/hishamkaram/delegation-layer/internal/admission/preparation"
	supervisorclient "github.com/hishamkaram/delegation-layer/internal/supervisor/client"
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	supervisorscheduling "github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/briefinput"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/resourcegate"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/superroute"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskmeta"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/tasksubmit"
	workspacetaskuse "github.com/hishamkaram/delegation-layer/internal/workspaces/taskuse"
)

// CreateTask creates an ordinary task without a resource check. Existing and
// partial-task recovery uses it; only a fresh dispatch carries a resource gate.
func CreateTask(selection supervisorconfiguration.AdmissionSelection, options CreationOptions, store *taskdir.Store, req taskspec.TaskRecord, brief []byte, briefPath string) CreationResult {
	return CreateTaskContext(context.Background(), selection, options, store, req, brief, briefPath)
}

func CreateTaskContext(ctx context.Context, selection supervisorconfiguration.AdmissionSelection, options CreationOptions, store *taskdir.Store, req taskspec.TaskRecord, brief []byte, briefPath string) CreationResult {
	return CreateGatedContext(ctx, selection, options, store, req, brief, briefPath, nil)
}

func CreateGatedContext(ctx context.Context, selection supervisorconfiguration.AdmissionSelection, options CreationOptions, store *taskdir.Store, req taskspec.TaskRecord, brief []byte, briefPath string, gate *resourcegate.Gate) (result CreationResult) {
	use, useErr := store.BeginRemoteDataUse(ctx, req)
	if useErr != nil {
		return creationFailure(result, CreationAdmission, admissionfailure.WithStage("protect-remote-data", useErr))
	}
	defer func() {
		if err := use.Close(); err != nil {
			result.Failure = errors.Join(result.Failure, err)
		}
	}()
	prepared, err := admissionpreparation.PrepareContext(ctx, selection, options.Admission, store, req)
	if err != nil {
		err = admissionfailure.WithStage("prepare-admission", annotateMissingDispatchStage("preparing inspection admission", err))
		return creationFailure(result, CreationAdmission, err)
	}
	result.Capability = &prepared.Capability
	profile, supervisor := prepared.Profile, prepared.Supervisor
	defer func() { supervisorclient.CloseMaintenance(supervisor, result.Err()) }()
	runner := prepared.RunnerExecutable
	if err = profile.ValidateAdmission(req); err != nil {
		return creationFailure(result, CreationProfile, admissionfailure.WithStage("validate-profile", err))
	}
	if err = gate.Refresh(ctx, supervisor.Binding(), options.Admission.Supervisor); err != nil {
		return creationFailure(result, CreationResources, admissionfailure.WithStage("check-resources", err))
	}
	runnerOwnership := prepared.RunnerOwnership
	meta := taskmeta.NewMeta(req, profile, supervisor.Binding(), runner, runnerOwnership, options.PublisherVersion)
	if brief == nil {
		brief, err = briefinput.ReadForRequest(briefPath, req)
		if err != nil {
			err = annotateMissingDispatchStage("reading brief", err)
			return creationFailure(result, CreationBrief, admissionfailure.WithStage("read-brief", err))
		}
	}
	var td *taskdir.TaskDir
	err = supervisorscheduling.WithAdmissionCreation(ctx, store.Root, supervisor.Binding(), supervisor.RuntimeBinding(), func(locked context.Context) error {
		if registerErr := use.Register(locked); registerErr != nil {
			return admissionfailure.WithStage("register-remote-data-use", registerErr)
		}
		result.TaskRecord = CreationRecordUnknown
		var createErr error
		td, createErr = store.CreateTaskContext(locked, req.TaskID, &req, brief, &meta)
		if createErr == nil {
			result.TaskRecord = CreationRecordCreated
		}
		if prooferr.AllErrorCauses(createErr, func(cause error) bool { return prooferr.DecisionIs(cause, taskretirement.ErrTaskPruned) }) {
			// The retired-ID fence refuses before the store writes anything.
			result.TaskRecord = CreationRecordNotCreated
		}
		return admissionfailure.WithStage("create-task-record", createErr)
	})
	if err != nil {
		if td != nil {
			err = errors.Join(err, td.Close())
		}
		err = annotateMissingDispatchStage("creating ordinary task", err)
		return creationFailure(result, CreationRecord, admissionfailure.WithStage("create-task-record", err))
	}
	result.TaskRecord = CreationRecordCreated
	if err = use.Close(); err != nil {
		return creationFailure(result, CreationRecord, admissionfailure.WithStage("release-remote-data-use", errors.Join(err, td.Close())))
	}
	use = nil
	persistedSupervisor := meta.SupervisorConfig
	result.Supervisor = &persistedSupervisor
	// The canonical task decides the winner before any capture obligation is
	// bound to its hash. Existing recovery repairs a missing obligation from
	// that same saved request; submission always follows a successful capture.
	if err = workspacetaskuse.RecordTaskCaptureContext(ctx, store, req); err != nil {
		return creationFailure(result, CreationCapture, admissionfailure.WithStage("record-workspace-capture", errors.Join(err, td.Close())))
	}
	submitted := tasksubmit.SubmitWithProfileContext(ctx, td, &req, &meta, supervisor, profile, tasksubmit.SubmissionOptions{Supervisor: superroute.SupervisorOptions{AdmissionStore: store}, RequestedRunner: runner, DefaultRunner: options.Admission.Supervisor.RunnerExecutable, OpenValidationStore: options.OpenValidationStore, ObserveValidationRoot: options.ObserveValidationRoot})
	result.Submission = &submitted
	return result
}
