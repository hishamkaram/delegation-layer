package transport

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

func endedContexts(t *testing.T) map[string]struct {
	ctx   context.Context
	cause error
} {
	t.Helper()
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, expire := context.WithDeadline(context.Background(), time.Unix(0, 0))
	t.Cleanup(expire)
	return map[string]struct {
		ctx   context.Context
		cause error
	}{
		"canceled": {canceled, context.Canceled},
		"expired":  {expired, context.DeadlineExceeded},
	}
}

func closedTimeout() <-chan time.Time {
	timeout := make(chan time.Time)
	close(timeout)
	return timeout
}

func requireDetach(t *testing.T, err error, pending *Pending, reason DetachReason, cause error) {
	t.Helper()
	var inFlight *InFlightError
	if !errors.As(err, &inFlight) || inFlight.Pending != pending {
		t.Fatalf("expected in-flight observation of the pending command, got %v", err)
	}
	if got := inFlight.DetachReason(); got != reason {
		t.Fatalf("detach reason = %d, want %d", got, reason)
	}
	if got := inFlight.CallerCause(); !errors.Is(got, cause) {
		t.Fatalf("caller cause = %v, want %v", got, cause)
	}
	// The unwrap contract is unchanged: unfinished work never exposes a
	// context leaf to existing classifiers.
	if !errors.Is(err, protocol.ErrInFlight) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("in-flight unwrap contract changed: %v", err)
	}
}

// Regression (#224): the caller's own ended context is recorded as the
// reason, with the context's error as its cause.
func TestObserveRecordsCallerDetach(t *testing.T) {
	for name, ended := range endedContexts(t) {
		t.Run(name, func(t *testing.T) {
			pending := NewPending([]string{"pueue", "--version"}, nil)
			_, err := observe(ended.ctx, pending, nil)
			requireDetach(t, err, pending, DetachCaller, ended.cause)
		})
	}
}

func TestObserveRecordsObservationTimeoutWithLiveCaller(t *testing.T) {
	pending := NewPending([]string{"pueue", "--version"}, nil)
	_, err := observe(context.Background(), pending, closedTimeout())
	requireDetach(t, err, pending, DetachObservationTimeout, nil)
}

// When the bound and the caller are both ready, the bound always wins, so an
// expired observation cannot be relabeled as the caller's interruption.
func TestObserveTimeoutWinsWhenCallerAlsoEnded(t *testing.T) {
	for name, ended := range endedContexts(t) {
		t.Run(name, func(t *testing.T) {
			pending := NewPending([]string{"pueue", "--version"}, nil)
			for range 500 {
				_, err := observe(ended.ctx, pending, closedTimeout())
				requireDetach(t, err, pending, DetachObservationTimeout, nil)
			}
		})
	}
	t.Run("zero ObserveCommand bound", func(t *testing.T) {
		canceled, cancel := context.WithCancel(context.Background())
		cancel()
		pending := NewPending([]string{"pueue", "--version"}, nil)
		for range 100 {
			_, err := ObserveCommand(canceled, pending, 0)
			requireDetach(t, err, pending, DetachObservationTimeout, nil)
		}
	})
}

func TestObserveCompletionWinsOverEveryDetach(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	pending := NewCompletedPending([]string{"pueue", "--version"}, CommandResult{Started: true, Stdout: []byte("pueue 4.0.4\n")})
	for range 500 {
		result, err := observe(canceled, pending, closedTimeout())
		if err != nil || string(result.Stdout) != "pueue 4.0.4\n" {
			t.Fatalf("completed command lost to a detach: %+v, %v", result, err)
		}
	}
}

func TestInFlightErrorZeroValueIsUnknown(t *testing.T) {
	inFlight := &InFlightError{Pending: NewPending(nil, nil)}
	if inFlight.DetachReason() != DetachUnknown || inFlight.CallerCause() != nil {
		t.Fatalf("literal in-flight error = %d/%v, want unknown with no cause", inFlight.DetachReason(), inFlight.CallerCause())
	}
	var missing *InFlightError
	if missing.DetachReason() != DetachUnknown || missing.CallerCause() != nil {
		t.Fatal("nil in-flight error must report unknown")
	}
}
