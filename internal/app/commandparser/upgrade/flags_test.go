package upgrade_test

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
)

func TestInvalidPolicyNeverMeansCancel(t *testing.T) {
	handoff := []string{"--archive=/a", "--archive-sha256=f", "--install-dir=/bin", "--channel=shell"}
	for _, args := range [][]string{{"--recover-login="}, {"--archive="}, {"--ask", "--tasks=cancel"}, {"--tasks=wait", "--tasks=cancel"}, {"--tasks=unknown"}, {"--continue", "--ask"}, {"--status", "--set-default=cancel"}, {"--ask=false"}, {"--continue=false"}, {"--keep-tasks"}, append([]string{"--keep-tasks", "--tasks=cancel"}, handoff...), append([]string{"--keep-tasks=false"}, handoff...)} {
		if _, err := app.ParseArguments(append([]string{"upgrade"}, args...)); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
	for _, args := range [][]string{{}, {"--ask"}, {"--tasks=manual"}, {"--tasks=wait"}, {"--status", "--json"}, {"--continue"}, {"--set-default=ask"}, append([]string{"--keep-tasks"}, handoff...)} {
		if _, err := app.ParseArguments(append([]string{"upgrade"}, args...)); err != nil {
			t.Errorf("refused %q: %v", args, err)
		}
	}
}
