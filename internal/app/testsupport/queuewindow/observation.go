package queuewindow

import (
	"context"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
)

const ObservationTimeout = 25 * time.Millisecond

func Wait(t *testing.T, ctx context.Context, signal <-chan struct{}, stage string) {
	t.Helper()
	select {
	case <-signal:
	case <-ctx.Done():
		t.Fatalf("timed out awaiting %s: %v", stage, ctx.Err())
	}
}

func AssertResult(t *testing.T, pending *pueue.Pending) {
	t.Helper()
	result, done := pending.Result()
	if !done || !result.Started || result.PID <= 0 || result.ExitCode != 0 || result.Err != nil {
		t.Fatalf("status did not retain its natural completion: result=%+v done=%t", result, done)
	}
}
