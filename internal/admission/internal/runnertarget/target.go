package runnertarget

import (
	installedrunner "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/runner"
	supervisorrunnerrepair "github.com/hishamkaram/delegation-layer/internal/supervisor/runnerrepair"
)

// configuredRole comes from application installation configuration, never the
// task's custom runner or the command being checked. Unchanged native-owned
// images do not depend on another installation lookup.
func ManagedSuccessor(configuredRole, recorded, selected string) (supervisorrunnerrepair.RunnerRepairTarget, error) {
	if recorded == selected {
		return supervisorrunnerrepair.RunnerRepairTarget{}, nil
	}
	installed, err := installedrunner.ResolveRunner("", configuredRole)
	if err != nil {
		return supervisorrunnerrepair.RunnerRepairTarget{}, err
	}
	return supervisorrunnerrepair.PlanQueuedRunnerRepairTarget(installed)
}
