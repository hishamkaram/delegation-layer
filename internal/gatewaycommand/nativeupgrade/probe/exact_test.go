package probe

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/testcontext"
)

func TestGUIUpgradeExpectedOperationNeverFallsBackToCurrentSupervisor(t *testing.T) {
	native, runner := upgradePublicFixture(t)
	native.expectedOperation = "upgrade-v1:" + strings.Repeat("a", 32)
	if _, err := native.Inspect(testcontext.Bounded(t), runner.root, runner.rootToken); err == nil || len(runner.calls) != 0 {
		t.Fatalf("missing exact operation fell back to current status: calls=%v err=%v", runner.calls, err)
	}
}
