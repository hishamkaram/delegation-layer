package inspectionlaunch

import (
	"context"
	"os"
	"time"

	installedrunner "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/runner"
	supervisorrunnerrepair "github.com/hishamkaram/delegation-layer/internal/supervisor/runnerrepair"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"

	"github.com/hishamkaram/delegation-layer/internal/config"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
)

func Validate(ctx context.Context, root string, operation *inspectionop.Operation, binding inspectioncontract.Binding, configuredRole string) error {
	if operation == nil || operation.Expired(time.Now()) {
		return task.ErrEvidenceFault
	}
	return validateCurrentInspectionWorker(ctx, root, operation, binding, configuredRole)
}

// validateCurrentInspectionWorker accepts the immutable worker path or an
// installed runner selected by the resolver and authorized by a durable managed upgrade.
func validateCurrentInspectionWorker(ctx context.Context, root string, operation *inspectionop.Operation, binding inspectioncontract.Binding, configuredRole string) error {
	current, err := os.Executable()
	if err != nil {
		return task.ErrEvidenceFault
	}
	current, err = config.CanonicalizePath(current)
	if err != nil {
		return task.ErrEvidenceFault
	}
	var target supervisorrunnerrepair.RunnerRepairTarget
	if current != binding.WorkerExecutable && binding.RunnerOwnership == metarecord.RunnerOwnershipManaged {
		installed, err := installedrunner.ResolveRunner("", configuredRole)
		if err != nil {
			return err
		}
		target, err = supervisorrunnerrepair.PlanQueuedRunnerRepairTarget(installed)
		if err != nil {
			return err
		}
	}
	return ValidateExecutable(ctx, root, operation, binding, current, target)
}

func ValidateExecutable(ctx context.Context, root string, operation *inspectionop.Operation, binding inspectioncontract.Binding, current string, target supervisorrunnerrepair.RunnerRepairTarget) error {
	if operation == nil {
		return task.ErrEvidenceFault
	}
	if ctx == nil {
		return context.Canceled
	}
	saved := operation.Request().Binding
	if !sameInspectionWorkerBinding(saved, binding) {
		return task.ErrEvidenceFault
	}
	canonical, err := config.CanonicalizePath(current)
	if err != nil {
		return task.ErrEvidenceFault
	}
	if canonical == binding.WorkerExecutable {
		return nil
	}
	if !managedInspectionWorkerBinding(saved, binding) {
		return task.ErrEvidenceFault
	}
	if err = target.ValidateExecutable(canonical); err != nil {
		return prooferr.Classify(task.ErrEvidenceFault, err)
	}
	authorized, err := operation.ManagedWorkerUpgradeAuthorizedContext(ctx)
	if err != nil {
		return err
	}
	if !authorized {
		return task.ErrEvidenceFault
	}
	return nil
}

func sameInspectionWorkerBinding(saved, current inspectioncontract.Binding) bool {
	return saved.WorkerExecutable == current.WorkerExecutable &&
		saved.WorkerSHA256 == current.WorkerSHA256 &&
		saved.RunnerOwnership == current.RunnerOwnership &&
		saved.WorkerExitProof == current.WorkerExitProof
}

func managedInspectionWorkerBinding(saved, binding inspectioncontract.Binding) bool {
	return saved.RunnerOwnership == metarecord.RunnerOwnershipManaged && binding.RunnerOwnership == metarecord.RunnerOwnershipManaged
}
