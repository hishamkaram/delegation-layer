package restartcommand

import (
	"testing"

	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
)

func TestSupervisorRuntimeRestartPendingPreflightKeepsOriginalIntent(t *testing.T) {
	for _, custody := range []infrarestart.RuntimeRestartCustody{
		infrarestart.RuntimeRestartCustodyAvailable,
		infrarestart.RuntimeRestartCustodyUnavailable,
		infrarestart.RuntimeRestartCustodyUnknown,
	} {
		if got := runtimeRestartPreflightNextAction(custody, true); got != "repeat_original_restart" {
			t.Errorf("pending %s offered a new startup token: %s", custody, got)
		}
	}
	if got := runtimeRestartPreflightNextAction(infrarestart.RuntimeRestartCustodyAvailable, false); got != "explicit_restart" {
		t.Fatalf("unfenced custody lost explicit operator action: %s", got)
	}
	if got := runtimeRestartPreflightNextAction(infrarestart.RuntimeRestartCustodyUnknown, false); got != "stop_and_report" {
		t.Fatalf("unknown custody offered restart: %s", got)
	}
}

func TestSupervisorRuntimeRestartPreflightNamesOnlyFreshCustodyRefusal(t *testing.T) {
	reason := string(infrapreparation.PreparationReasonRuntimeRestartCustodyUnavailable)
	for _, test := range []struct {
		custody infrarestart.RuntimeRestartCustody
		pending bool
		want    string
	}{
		{infrarestart.RuntimeRestartCustodyUnavailable, false, reason},
		{infrarestart.RuntimeRestartCustodyUnavailable, true, ""},
		{infrarestart.RuntimeRestartCustodyAvailable, false, ""},
		{infrarestart.RuntimeRestartCustodyUnknown, false, ""},
	} {
		if got := runtimeRestartPreflightReason(test.custody, test.pending); got != test.want {
			t.Errorf("preflight reason for %s pending=%t = %q, want %q", test.custody, test.pending, got, test.want)
		}
	}
}
