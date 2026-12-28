package existingtask

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	supervisorretry "github.com/hishamkaram/delegation-layer/internal/supervisor/retry"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchinput"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/handoff"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/replay"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/submitrecovery"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskcreation"
)

func DispatchExisting(options ExistingTaskOptions, store *taskdir.Store, td *taskdir.TaskDir, req taskspec.TaskRecord) (result ExistingTaskResult) {
	return DispatchExistingContext(context.Background(), options, store, td, req)
}

func DispatchExistingContext(ctx context.Context, options ExistingTaskOptions, store *taskdir.Store, td *taskdir.TaskDir, req taskspec.TaskRecord) (result ExistingTaskResult) {
	return DispatchLoadedContext(ctx, options, store, td, req, dispatchinput.Content{})
}

// DispatchLoadedContext recovers a saved request. Ordinary dispatch carries its
// validated inputs. Existing-only reconciliation cannot create missing records.
func DispatchLoadedContext(ctx context.Context, options ExistingTaskOptions, store *taskdir.Store, td *taskdir.TaskDir, req taskspec.TaskRecord, brief dispatchinput.Content) (result ExistingTaskResult) {
	defer func() { result.TaskCloseError = td.Close() }()
	oldReq, oldMeta, err := td.PreparedRecords()
	if err != nil {
		if options.ExistingOnly {
			return existingFailure(result, ExistingPreparation, td.ProvePreparedRefusal(err))
		}
		created := taskcreation.CreateTaskContext(ctx, options.Selection, options.Creation, store, req, brief.Inline(), options.BriefPath)
		result.Creation = &created
		return result
	}

	if !replay.MatchesExistingDispatch(options.RequestedBudget, options.InteractionOmitted, options.Selection.ConfigPath, &req, oldReq, oldMeta) {
		return existingFailure(result, ExistingPreparation, td.ProvePreparedConflict(task.ErrRequestConflict))
	}
	// The queue is repaired and reconciled on a submission found here, so it
	// is read before the durable inspection: that inspection's barrier of the
	// task directory then proves it at no further cost.
	submit, submitErr := td.ReadSubmission()
	inspection, inspectErr := td.InspectDurableContext(ctx)
	if inspectErr != nil {
		return existingFailure(result, ExistingPreparation, inspectErr)
	}
	result.InteractionMode = interactionmode.Of(oldReq.RequestedConfig.Interactive)
	// The capture obligation binds this exact saved request. A failed
	// inspection must leave the reservation available for recovery.
	if err = recordExistingCapture(ctx, store, *oldReq); err != nil {
		return existingFailure(result, ExistingPreparation, err)
	}
	result.RootID, result.TaskID = oldReq.RootID, oldReq.TaskID
	result.Inspection = inspection
	if inspection.Terminal() {
		if releaseErr := handoff.ReleaseContext(ctx, td, oldReq, inspection.Outcome); releaseErr != nil {
			return existingFailure(result, ExistingTerminalRelease, releaseErr)
		}
		return result
	}
	if submitErr == nil {
		if err = supervisorretry.RepairQueueForSubmittedTask(ctx, store, submit, oldMeta, options.Creation.Admission.Supervisor); err != nil {
			return existingFailure(result, ExistingPreparation, err)
		}
		control := existingSupervisorOptions(options, options.Creation.Admission.Supervisor.Control)
		control.AdmissionStore = store
		submitted := submitrecovery.ReconcileSubmittedContext(ctx, store.Root, td, oldReq, oldMeta, submit, control)
		result.Submission = &submitted
		return result
	}
	if !task.RecordAbsent(submitErr) {
		return existingFailure(result, ExistingPreparation, submitErr)
	}
	if options.Selection.Runner != "" && options.Selection.Runner != oldMeta.RunnerExecutable {
		return existingFailure(result, ExistingExplicitRunner, taskfault.ErrIdentityMismatch)
	}
	if err = supervisorretry.RepairQueueForTask(ctx, store, oldMeta.SupervisorConfig, oldMeta, options.Creation.Admission.Supervisor); err != nil {
		return existingFailure(result, ExistingPreparation, err)
	}
	return retryExistingTask(ctx, options, store, td, oldReq, oldMeta, inspection.StartExists, result)
}
