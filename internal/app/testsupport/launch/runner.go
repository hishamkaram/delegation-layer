package launch

import (
	"testing"

	supervisorrunnerrepair "github.com/hishamkaram/delegation-layer/internal/supervisor/runnerrepair"
)

// A test's explicit installed-role selection is data, never native ownership.
func RunnerRepairTarget(t *testing.T, installed string) supervisorrunnerrepair.RunnerRepairTarget {
	t.Helper()
	target, err := supervisorrunnerrepair.PlanQueuedRunnerRepairTarget(installed)
	if err != nil {
		t.Fatal(err)
	}
	return target
}
