package wire

import (
	"strings"
	"testing"

	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	silencepolicy "github.com/hishamkaram/delegation-layer/internal/task/silence"
)

func TestNamedCausesAreBoundToStopMessages(t *testing.T) {
	for _, cause := range []string{silencepolicy.StopCauseOutputSilence, lifetimerecord.LifetimeTerminationRecovery} {
		message := Message{Version: ProtocolVersion, Type: Stop, TaskID: strings.Repeat("a", 32), Cause: cause}
		if err := validateLifetimeMessage(message); err != nil {
			t.Fatal(err)
		}
		message.Type = Close
		if err := validateLifetimeMessage(message); err == nil {
			t.Fatalf("%s accepted on completion", cause)
		}
	}
	for _, cause := range []string{"untrusted", lifetimerecord.LifetimeTerminationRequested, lifetimerecord.LifetimeTerminationBudget} {
		if err := validateLifetimeMessage(Message{Version: ProtocolVersion, Type: Stop, TaskID: strings.Repeat("a", 32), Cause: cause}); err == nil {
			t.Fatalf("stop cause %q accepted", cause)
		}
	}
}
