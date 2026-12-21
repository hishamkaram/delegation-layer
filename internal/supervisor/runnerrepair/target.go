package runnerrepair

import (
	"fmt"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/legacyref"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	installrunner "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/runner"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

// RunnerRepairTarget is an immutable plan produced by PlanQueuedRunnerRepairTarget.
// Only this package selects the installed role; the value grants no launch authority.
type RunnerRepairTarget struct {
	executable string
}

func PlanQueuedRunnerRepairTarget(runnerExecutable string) (RunnerRepairTarget, error) {
	runner, err := installrunner.ResolveRunner(runnerExecutable, "")
	if err != nil {
		return RunnerRepairTarget{}, err
	}
	if legacyref.IsLegacyStateRunnerPath(filepath.Dir(filepath.Dir(runner)), runner) {
		return RunnerRepairTarget{}, fmt.Errorf("%w: historical runner copy is not an installed role", queueprotocol.ErrConfiguration)
	}
	return RunnerRepairTarget{executable: runner}, nil
}

// ValidateExecutable checks the resolver's selected installed path and current
// executable metadata. Ownership and immutable command identity are separate.
func (target RunnerRepairTarget) ValidateExecutable(path string) error {
	if target.executable == "" || path != target.executable {
		return taskfault.ErrIdentityMismatch
	}
	_, err := installrunner.ResolveRunner(path, "")
	return err
}
