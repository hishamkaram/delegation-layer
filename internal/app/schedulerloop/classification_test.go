package schedulerloop

import (
	"errors"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"

	runfailure "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/failure"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func TestSchedulerCleanupClassificationPrecedesStorageIncompatibility(t *testing.T) {
	for _, fixture := range []struct {
		name         string
		cause        error
		resident     bool
		cleanup      bool
		incompatible bool
	}{
		{"cleanup", runfailure.ErrTaskCleanupUnresolved, true, true, false},
		{"cleanup with invariant", errors.Join(runfailure.ErrTaskCleanupUnresolved, task.ErrInvariantFault), true, true, false},
		{"cleanup with schema", errors.Join(runfailure.ErrTaskCleanupUnresolved, taskfault.ErrUnsupportedSchema), true, true, false},
		{"ordinary invariant", task.ErrInvariantFault, true, false, true},
		{"ordinary fault", os.ErrPermission, true, false, false},
		{"foreground cleanup", runfailure.ErrTaskCleanupUnresolved, false, false, false},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			result := schedulerRuntimeError(fixture.cause, fixture.resident)
			if errors.Is(result, protocol.ErrCleanupUnresolved) != fixture.cleanup || errors.Is(result, protocol.ErrIncompatible) != fixture.incompatible || !errors.Is(result, fixture.cause) {
				t.Fatalf("scheduler lost cleanup precedence or original cause: %v", result)
			}
		})
	}
}
