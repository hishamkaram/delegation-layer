package stagerace_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/stagerace"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

type retained struct{ error }

func (e retained) Unwrap() error    { return e.error }
func (retained) AsCleanup(any) bool { return false }

func TestReobserveRequiresCleanUnknown(t *testing.T) {
	unknown := protocol.ErrUnknown
	for _, tc := range []struct {
		name    string
		state   protocol.State
		pending bool
		err     error
		want    bool
	}{
		{"success", protocol.StateQueued, false, nil, false},
		{"advanced", protocol.StateQueued, false, errors.Join(unknown, nil), true},
		{"context", protocol.StateRunning, false, fmt.Errorf("queue: %w", unknown), true},
		{"release", protocol.StateEnded, false, errors.Join(unknown, errors.New("unlock")), false},
		{"proof", protocol.StateQueued, false, errors.Join(unknown, prooferr.ErrUncertainDurability), false},
		{"cleanup", protocol.StateQueued, false, retained{unknown}, false},
		{"pending", protocol.StateUnknown, true, unknown, false},
		{"in flight", protocol.StateUnknown, false, errors.Join(unknown, protocol.ErrInFlight), false},
		{"receipt callback", protocol.StateStashed, false, unknown, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := stagerace.CanReobserve(tc.state, tc.pending, tc.err); got != tc.want {
				t.Errorf("can reobserve = %t, want %t", got, tc.want)
			}
		})
	}
}
