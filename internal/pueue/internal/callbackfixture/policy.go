package callbackfixture

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

type State struct {
	Name, Source string
	Want         protocol.State
}

func States() []State {
	return []State{
		{"running", `{"Running":{"enqueued_at":"2026-09-13T20:00:00Z","start":"2026-09-13T20:00:01Z"}}`, protocol.StateRunning},
		{"paused", `{"Paused":{"enqueued_at":"2026-09-13T20:00:00Z","start":"2026-09-13T20:00:01Z"}}`, protocol.StateRunning},
		{"queued", `{"Queued":{"enqueued_at":"2026-09-13T20:00:00Z"}}`, protocol.StateQueued},
		{"stashed", `{"Stashed":{"enqueue_at":null}}`, protocol.StateStashed},
		{"locked", `{"Locked":{"previous_status":{"Queued":{"enqueued_at":"2026-09-13T20:00:00Z"}}}}`, protocol.StateUnknown},
	}
}

type Trial struct {
	t        *testing.T
	expected supervisorref.SupervisorRef
	state    protocol.State
	busy     error
	calls    int
}

func New(t *testing.T, expected supervisorref.SupervisorRef, state protocol.State, busy error) *Trial {
	return &Trial{t: t, expected: expected, state: state, busy: busy}
}
func (trial *Trial) Calls() int { return trial.calls }
func (trial *Trial) Prepare(_ context.Context, _ string, binding supervisorref.SupervisorRef, jobs []queuestatus.Job) error {
	if binding != trial.expected || len(jobs) != 1 || jobs[0].State != trial.state {
		trial.t.Fatalf("raw state changed before preparer: binding=%+v jobs=%+v", binding, jobs)
	}
	trial.calls++
	return nil
}

func (trial *Trial) Authorize(context.Context, string, supervisorref.SupervisorRef, []queuestatus.Job) error {
	if trial.calls != 1 {
		trial.t.Fatal("authorizer ran before terminal evidence preparer")
	}
	trial.calls++
	return trial.busy
}

type retainedCallbackPolicyError struct{ cause error }

func (e *retainedCallbackPolicyError) Error() string           { return e.cause.Error() }
func (e *retainedCallbackPolicyError) Unwrap() error           { return e.cause }
func (e *retainedCallbackPolicyError) RetainsResidentCleanup() {}

type Policy struct {
	Name string
	Err  error
	Pure bool
}

func Faults(busy error) []Policy {
	independent := errors.New("independent policy close failure")
	retained := &retainedCallbackPolicyError{cause: busy}
	return []Policy{
		{"pure", busy, true},
		{"wrapped pure", fmt.Errorf("queue policy: %w", busy), true},
		{"mixed close", errors.Join(busy, independent), false},
		{"mixed cancellation", errors.Join(busy, context.Canceled), false},
		{"retained", retained, false},
	}
}
