package runnerrepair

import (
	"context"
	"errors"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/runneridentity"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/runnerrepair/inspectionqueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func AuthorizeQueuedInspectionRunnerUpgrade(ctx context.Context, store *taskdir.Store, replacement queueprotocol.RunnerCommandReplacement, target RunnerRepairTarget) (resultErr error) {
	if store == nil || !replacement.Inspection || replacement.RootID != store.RootID || replacement.RootPath != store.Root {
		return taskfault.ErrIdentityMismatch
	}
	if err := target.ValidateExecutable(replacement.NewRunner); err != nil {
		return err
	}
	operation, err := inspectionop.LoadOperationContext(ctx, store, replacement.TaskID)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
	request := operation.Request()
	identity := request.SupervisorIdentity()
	if err = inspectionqueue.ValidateReplacement(store, replacement, request, identity); err != nil {
		return err
	}
	return authorizeInspectionManagedWorker(ctx, operation, request.Binding)
}

func authorizeInspectionManagedWorker(ctx context.Context, operation *inspectionop.Operation, binding inspectioncontract.Binding) error {
	if binding.RunnerOwnership != taskmeta.RunnerOwnershipManaged {
		return task.ErrEvidenceFault
	}
	authorized, err := operation.ManagedWorkerUpgradeAuthorizedContext(ctx)
	if err != nil {
		return err
	}
	if authorized {
		return nil
	}
	if !runneridentity.ManagedInspectionWorkerExecutable(binding) {
		return task.ErrEvidenceFault
	}
	if err = inspectionqueue.ValidateInspectionRunner(operation, binding.WorkerExecutable); err != nil {
		return err
	}
	return operation.AuthorizeManagedWorkerUpgradeContext(ctx)
}
