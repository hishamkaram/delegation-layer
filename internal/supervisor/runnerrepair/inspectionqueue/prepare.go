package inspectionqueue

import (
	"context"
	"errors"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/runneridentity"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/runnerrepair/internal/workspacejob"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func ValidateInspectionRunner(operation *inspectionop.Operation, runner string) error {
	if operation == nil || runner == "" {
		return task.ErrEvidenceFault
	}
	binding := operation.Request().Binding
	if runner != binding.WorkerExecutable {
		return taskfault.ErrIdentityMismatch
	}

	return nil
}

func PrepareQueuedInspectionRunnerCommand(ctx context.Context, store *taskdir.Store, supervisor *pueue.Client, job queuestatus.Job, taskID string) (_ queueprotocol.RunnerCommandReplacement, eligible bool, resultErr error) {
	if err := recordid.ValidateTaskID(taskID); err != nil {
		return queueprotocol.RunnerCommandReplacement{}, false, taskfault.ErrIdentityMismatch
	}
	if owned, err := workspacejob.Owned(ctx, store, supervisor, job, taskID); owned || err != nil {
		return queueprotocol.RunnerCommandReplacement{}, false, err
	}
	operation, err := inspectionop.LoadOperationContext(ctx, store, taskID)
	if err != nil {
		return queueprotocol.RunnerCommandReplacement{}, false, err
	}
	defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
	request := operation.Request()
	identity := request.SupervisorIdentity()
	if err = validateQueuedInspectionIdentity(store, supervisor, job, request, identity); err != nil {
		return queueprotocol.RunnerCommandReplacement{}, false, err
	}
	eligible, err = queuedInspectionWorkerUpgradeEligible(ctx, operation, request.Binding)
	if err != nil {
		return queueprotocol.RunnerCommandReplacement{}, false, err
	}
	if !eligible {
		return queueprotocol.RunnerCommandReplacement{}, false, nil
	}
	return queueprotocol.RunnerCommandReplacement{
		NumericID:       job.ID,
		RootID:          store.RootID,
		TaskID:          taskID,
		Label:           identity.Label(),
		RootPath:        store.Root,
		OldRunner:       request.Binding.WorkerExecutable,
		Inspection:      true,
		InspectionGroup: request.Group,
	}, true, nil
}

func validateQueuedInspectionIdentity(store *taskdir.Store, supervisor *pueue.Client, job queuestatus.Job, request inspectioncontract.RequestRecord, identity queueprotocol.InspectionIdentity) error {
	if request.RootID != store.RootID || request.IdentityID() != identity.TaskID || request.Task.RootID != store.RootID || request.Task.TaskID != request.TaskID || request.Group != identity.Group() || request.Label != identity.Label() {
		return taskfault.ErrIdentityMismatch
	}
	if job.Label == nil || *job.Label != identity.Label() || job.Group != identity.Group() || !supervisorref.SameSupervisorIdentity(request.Binding.Supervisor, supervisor.Binding()) {
		return queueprotocol.ErrBinding
	}
	return nil
}

func queuedInspectionWorkerUpgradeEligible(ctx context.Context, operation *inspectionop.Operation, binding inspectioncontract.Binding) (bool, error) {
	if binding.RunnerOwnership != taskmeta.RunnerOwnershipManaged {
		return false, nil
	}
	authorized, err := operation.ManagedWorkerUpgradeAuthorizedContext(ctx)
	if err != nil || authorized {
		return authorized, err
	}
	if !runneridentity.ManagedInspectionWorkerExecutable(binding) {
		return false, nil
	}
	if err = ValidateInspectionRunner(operation, binding.WorkerExecutable); err != nil {
		return false, err
	}
	return true, nil
}
