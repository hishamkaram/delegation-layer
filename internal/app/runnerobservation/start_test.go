package runnerobservation_test

import (
	"errors"
	"testing"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/runnerpolicy"
)

func TestRunnerStartStateErrorRefusesUnknownBeforeProviderStart(t *testing.T) {
	cases := []struct {
		name      string
		state     queueprotocol.State
		wantError bool
		wantCause error
	}{
		{name: "queued", state: queueprotocol.StateQueued},
		{name: "running", state: queueprotocol.StateRunning},
		{name: "ended", state: queueprotocol.StateEnded, wantError: true},
		{name: "unknown", state: queueprotocol.StateUnknown, wantError: true, wantCause: queueprotocol.ErrUnknown},
		{name: "unsupported", state: queueprotocol.State("paused"), wantError: true, wantCause: queueprotocol.ErrUnknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := runnerpolicy.RunnerStartStateError(tc.state)
			if tc.wantError != (err != nil) {
				t.Fatalf("state %q error=%v, wantError=%t", tc.state, err, tc.wantError)
			}
			if tc.wantCause != nil && !errors.Is(err, tc.wantCause) {
				t.Fatalf("state %q error=%v does not preserve %v", tc.state, err, tc.wantCause)
			}
		})
	}
}
