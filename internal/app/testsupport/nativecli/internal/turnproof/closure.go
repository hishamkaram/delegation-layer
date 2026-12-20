package turnproof

import (
	"errors"
	"fmt"
	"testing"

	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
)

func Assert(t *testing.T, evidence taskfacts.TaskEvidence) {
	t.Helper()
	life := evidence.Lifetime
	closure, err := lifetimeclosure.ResolveLifetimeClosure(life)
	if err != nil || closure.Kind != lifetimeclosure.LifetimeClosureRegisteredNative || closure.Reference != lifetimeclosure.LifetimeClosureReferenceWorkerWait {
		t.Fatalf("live Codex lacks canonical native worker closure: kind=%s", closure.Kind)
	}
	if err = validateRuntimeRestartLiveCodexLaunches(evidence); err != nil {
		t.Fatal(err)
	}
	assertRuntimeRestartLiveCodexWorkerWait(t, life)
}

// For this noninteractive, unmanaged Codex task, Fresh runs one exec --help
// capability command in the same guardian scope before Run starts one provider
// turn. Both native Starts belong to the canonical launch set. There is no
// version probe (probe.inspectRuntimeWithHelp) or workspace baseline command.
func validateRuntimeRestartLiveCodexLaunches(evidence taskfacts.TaskEvidence) error {
	const expectedScopeLaunches = 2 // One required capability command + one turn.
	life := evidence.Lifetime
	if evidence.Started == nil || len(life.Launches) != expectedScopeLaunches {
		return errors.New("live Codex requires its provider started receipt and exactly one capability launch plus one provider turn")
	}
	if life.Termination == nil || !life.Termination.ScopeEmpty || life.Termination.LaunchCount != expectedScopeLaunches {
		return errors.New("live Codex requires empty-scope termination covering both capability and provider launches")
	}
	return nil
}

func ClosureFacts(evidence taskfacts.TaskEvidence, closure lifetimeclosure.LifetimeClosure) string {
	life := evidence.Lifetime
	var terminated uint64
	empty := false
	if life.Termination != nil {
		terminated, empty = life.Termination.LaunchCount, life.Termination.ScopeEmpty
	}
	wait, exit := "missing", "missing"
	if life.WorkerWait != nil {
		wait = string(life.WorkerWait.Result)
		if life.WorkerWait.ExitCode != nil {
			exit = fmt.Sprint(*life.WorkerWait.ExitCode)
		}
	}
	return fmt.Sprintf("task=%s started=%t scope_launches=%d termination=%t terminated_launches=%d scope_empty=%t worker_wait=%s worker_wait_exit=%s closure=%s reference=%s", evidence.TaskID, evidence.Started != nil, len(life.Launches), life.Termination != nil, terminated, empty, wait, exit, closure.Kind, closure.Reference)
}

func assertRuntimeRestartLiveCodexWorkerWait(t *testing.T, life lifetimeclosure.LifetimeEvidence) {
	t.Helper()
	if life.Worker == nil || life.WorkerWait == nil || life.WorkerWait.Result != lifetimerecord.LifetimeWorkerWaitSuccess || life.WorkerWait.ExitCode == nil || *life.WorkerWait.ExitCode != 0 || life.WorkerWait.ChildPID != life.Worker.PID {
		t.Fatal("live Codex managed worker did not report its actual successful Wait")
	}
}
