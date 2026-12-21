//go:build darwin || linux

package scenario_test

import (
	"syscall"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/installerfixture/internal/scenario"
)

func TestCleanupHasOnlyOneFixedSignalSequence(t *testing.T) {
	steps, err := scenario.Steps("TERM-install-cleanup")
	if err != nil || len(steps) != 2 || steps[0].Phase != "install" || steps[0].Signal != syscall.SIGTERM ||
		steps[1].Phase != "cleanup" || steps[1].Signal != syscall.SIGHUP {
		t.Fatalf("cleanup scenario = %v, %v", steps, err)
	}
	for _, name := range []string{"TERM-curl-cleanup", "INT-install-cleanup", "TERM-install-1", "KILL-install", "cleanup", ""} {
		if rejected, rejectErr := scenario.Steps(name); rejectErr == nil || len(rejected) != 0 {
			t.Fatalf("unsupported installer interruption %q allowed: %v, %v", name, rejected, rejectErr)
		}
	}
}
