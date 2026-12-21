package runnercheck

import (
	"context"
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionid"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/runnertarget"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	supervisorrunner "github.com/hishamkaram/delegation-layer/internal/supervisor/runner"
	supervisorrunneridentity "github.com/hishamkaram/delegation-layer/internal/supervisor/runneridentity"
	supervisorrunnerrepair "github.com/hishamkaram/delegation-layer/internal/supervisor/runnerrepair"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Validate(root string, candidate providercandidate.ProfileCandidate, req taskspec.TaskRecord, meta taskmeta.MetaRecord, store *taskdir.Store, currentExecutable, runnerOwnership, configuredRole string) error {
	if candidate.Inspection == nil || meta.RuntimePreflightSHA256 != "" {
		if currentExecutable == "" {
			var err error
			currentExecutable, err = os.Executable()
			if err != nil {
				return err
			}
		}
		var target supervisorrunnerrepair.RunnerRepairTarget
		if runnerOwnership == taskmeta.RunnerOwnershipManaged {
			var err error
			target, err = runnertarget.ManagedSuccessor(configuredRole, meta.RunnerExecutable, currentExecutable)
			if err != nil {
				return err
			}
		}
		return supervisorrunner.ValidateManagedOrdinaryRunnerExecutable(meta.RunnerExecutable, currentExecutable, runnerOwnership, target)
	}
	return validateInspectionRunnerExecutable(root, req, store, currentExecutable, runnerOwnership, configuredRole)
}

func validateInspectionRunnerExecutable(root string, req taskspec.TaskRecord, store *taskdir.Store, currentExecutable, runnerOwnership, configuredRole string) (resultErr error) {
	if store == nil {
		return task.ErrEvidenceFault
	}
	operation, err := inspectionid.LoadInspectionOperationContext(context.Background(), store, req)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
	if currentExecutable == "" {
		currentExecutable, err = os.Executable()
		if err != nil {
			return task.ErrEvidenceFault
		}
	}
	binding := operation.Request().Binding
	var target supervisorrunnerrepair.RunnerRepairTarget
	if supervisorrunneridentity.ManagedInspectionBinding(root, binding) && runnerOwnership == taskmeta.RunnerOwnershipManaged {
		target, err = runnertarget.ManagedSuccessor(configuredRole, binding.WorkerExecutable, currentExecutable)
		if err != nil {
			return err
		}
		if binding.RunnerOwnership == "" && currentExecutable != binding.WorkerExecutable {
			if _, err = operation.ReadProofContext(context.Background()); err != nil {
				return err
			}
		}
	}
	return supervisorrunner.ValidateProviderRunnerExecutable(root, binding, runnerOwnership, currentExecutable, target)
}
