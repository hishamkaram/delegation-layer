package continuationview_test

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/continuationview"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestContinuationCommandPreservesCustomRunner(t *testing.T) {
	taskID := strings.Repeat("a", 32)
	got := continuationview.Command("/tmp/state", taskID, "/tmp/custom runner", nil)
	want := "delegate --root '/tmp/state' --runner '/tmp/custom runner' continue --task " + taskID + " --budget BUDGET --json"
	if got != want {
		t.Fatalf("continuation command = %q, want %q", got, want)
	}
}

func TestContinuationCommandPreservesExternalSupervisor(t *testing.T) {
	taskID := strings.Repeat("b", 32)
	supervisor := &supervisorref.SupervisorRef{ConfigPath: "/tmp/external pueue.yml"}
	got := continuationview.Command("/tmp/state", taskID, "", supervisor)
	want := "delegate --root '/tmp/state' --pueue-config '/tmp/external pueue.yml' continue --task " + taskID + " --budget BUDGET --json"
	if got != want {
		t.Fatalf("continuation command = %q, want %q", got, want)
	}
}
