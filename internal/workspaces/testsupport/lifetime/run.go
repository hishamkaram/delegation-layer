package lifetime

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
)

// RunRealGuardianLifetime drives the production guardian through one complete
// native lifetime over operation's real records. live runs while the lifetime
// is registered and its worker is running, before the exact worker Wait.
func RunRealGuardianLifetime(t *testing.T, store *taskdir.Store, operation *workspaceoperation.Operation, live func()) {
	t.Helper()
	fixture := GuardianWithRealRecords(t, store, operation)
	fixture.Hello(t)
	live()
	fixture.RunCommand(t)
	fixture.CloseTask(t)
	fixture.ReleaseWorker()
	if err := fixture.WaitRun(t); err != nil {
		t.Fatal(err)
	}
}
