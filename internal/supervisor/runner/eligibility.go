package runner

import (
	"os"
	"path/filepath"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/runneridentity"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/runnerrepair"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func ValidateManagedOrdinaryRunnerExecutable(recorded, current, ownership string, target runnerrepair.RunnerRepairTarget) error {
	if ownership != taskmeta.RunnerOwnershipManaged {
		return nil
	}
	if current == "" {
		var err error
		current, err = os.Executable()
		if err != nil {
			return task.ErrEvidenceFault
		}
	}
	return validateManagedRunningRunner(recorded, current, target)
}

// Native lifetime ownership verifies the executing process. The resolver owns
// successor role selection; recorded paths do not claim byte immutability.
func validateManagedRunningRunner(recorded, current string, target runnerrepair.RunnerRepairTarget) error {
	if !filepath.IsAbs(current) || filepath.Clean(current) != current {
		return task.ErrEvidenceFault
	}
	if current == recorded {
		return nil
	}
	if err := target.ValidateExecutable(current); err != nil {
		return prooferr.Classify(task.ErrEvidenceFault, err)
	}
	return nil
}

// Inspection-worker upgrades also require their independent request journal.
func ValidateProviderRunnerExecutable(root string, binding inspectioncontract.Binding, taskOwnership, current string, target runnerrepair.RunnerRepairTarget) error {
	if !filepath.IsAbs(current) || filepath.Clean(current) != current {
		return task.ErrEvidenceFault
	}
	if current == binding.WorkerExecutable {
		return nil
	}
	if !runneridentity.ManagedInspectionBinding(root, binding) || taskOwnership != taskmeta.RunnerOwnershipManaged {
		return task.ErrEvidenceFault
	}
	return validateManagedRunningRunner(binding.WorkerExecutable, current, target)
}
