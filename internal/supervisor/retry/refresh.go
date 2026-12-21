package retry

import (
	"context"
	"fmt"

	supervisorbinding "github.com/hishamkaram/delegation-layer/internal/supervisor/binding"
	supervisorclient "github.com/hishamkaram/delegation-layer/internal/supervisor/client"
	supervisorconfig "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	supervisorcontinuation "github.com/hishamkaram/delegation-layer/internal/supervisor/continuation"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	installrunner "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/runner"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/runneridentity"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/runnerrepair/taskqueue"
	supervisortaskcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/taskcontrol"
	taskpreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/taskcontrol/preparation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	tasksubmit "github.com/hishamkaram/delegation-layer/internal/task/submitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func RefreshManagedRetryRunnerContext(ctx context.Context, selection supervisorconfig.AdmissionSelection, defaultRunner string, root string, td *taskdir.TaskDir, meta *taskmeta.MetaRecord) (supervisorconfig.AdmissionSelection, bool, error) {
	ownership, err := runneridentity.RunnerOwnershipForTaskContext(ctx, root, td, meta)
	if err != nil {
		return selection, false, err
	}
	if meta == nil || ownership != taskmeta.RunnerOwnershipManaged {
		return selection, false, nil
	}
	if selection.Runner != "" {
		if selection.Runner != meta.RunnerExecutable {
			return selection, false, taskfault.ErrIdentityMismatch
		}
		return selection, false, nil
	}
	recorded, err := supervisorcontinuation.ContinuationRunner(root, meta.RunnerExecutable, ownership)
	if err != nil {
		return selection, false, err
	}
	runner, err := installrunner.ResolveRunner(recorded, defaultRunner)
	if err != nil {
		return selection, false, fmt.Errorf("resolve current managed task runner: %w", err)
	}
	if meta.RunnerOwnership == "" {
		if err = taskqueue.RecordManagedRunnerMigration(ctx, root, td, meta); err != nil {
			return selection, false, fmt.Errorf("record managed task runner migration: %w", err)
		}
	}
	selection.Runner = runner
	selection.RunnerOwnership = taskmeta.RunnerOwnershipManaged
	return selection, true, nil
}

func RepairQueueForTask(ctx context.Context, store *taskdir.Store, binding supervisorref.SupervisorRef, meta *taskmeta.MetaRecord, options supervisorconfig.AdmissionOptions) error {
	return repairQueueForTask(ctx, store, binding, meta, supervisortaskcontrol.TaskSupervisorObservationOptions{Control: options.Control, Lookup: options.Lookup(), RunnerExecutable: options.RunnerExecutable, Routing: options.Routing})
}

// Submitted recovery selects its committed submission, rather than falling
// back to the task's earlier preparation slot for the same logical binding.
func RepairQueueForSubmittedTask(ctx context.Context, store *taskdir.Store, submission *tasksubmit.SubmitRecord, meta *taskmeta.MetaRecord, options supervisorconfig.AdmissionOptions) error {
	if submission == nil {
		return task.ErrEvidenceFault
	}
	source, err := supervisorbinding.NewSavedBindingSource(submission.RootID, infrabinding.SavedBindingTaskSubmission, submission.TaskID, "", submission.Supervisor)
	if err != nil {
		return err
	}
	return repairQueueForTask(ctx, store, submission.Supervisor, meta, supervisortaskcontrol.TaskSupervisorObservationOptions{Control: options.Control, Lookup: options.Lookup(), RunnerExecutable: options.RunnerExecutable, Routing: options.Routing, Source: source})
}

func repairQueueForTask(ctx context.Context, store *taskdir.Store, binding supervisorref.SupervisorRef, meta *taskmeta.MetaRecord, configuration supervisortaskcontrol.TaskSupervisorObservationOptions) (resultErr error) {
	client, err := taskpreparation.PrepareTaskSupervisorWithRouting(ctx, store, binding, meta, configuration)
	if err != nil || client == nil {
		return privateadmission.ClosePrivateAdmissionTransition(client, err)
	}
	defer func() { supervisorclient.CloseMaintenance(client, resultErr) }()
	return nil
}
