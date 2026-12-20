package wire

import (
	"testing"

	silencepolicy "github.com/hishamkaram/delegation-layer/internal/task/silence"
)

func TestOutputSilenceCauseIsBoundToStopMessage(t *testing.T) {
	message := Message{Version: ProtocolVersion, Type: Stop, TaskID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Cause: silencepolicy.StopCauseOutputSilence}
	if err := validateLifetimeMessage(message); err != nil {
		t.Fatal(err)
	}
	message.Type = Close
	if err := validateLifetimeMessage(message); err == nil {
		t.Fatal("output silence cause accepted on completion")
	}
	message.Type = Stop
	message.Cause = "untrusted"
	if err := validateLifetimeMessage(message); err == nil {
		t.Fatal("unknown stop cause accepted")
	}
}
