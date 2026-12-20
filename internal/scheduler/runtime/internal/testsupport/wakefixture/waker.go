package wakefixture

import (
	"context"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testsupport/testgate"
)

type Waker struct {
	waits chan Gate
}

type Gate struct {
	Context context.Context
	Wake    chan struct{}
}

func New() *Waker {
	return &Waker{waits: make(chan Gate, 8)}
}

func (w *Waker) Wait(ctx context.Context) error {
	wait := Gate{Context: ctx, Wake: make(chan struct{})}
	select {
	case w.waits <- wait:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-wait.Wake:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func Next(t *testing.T, waker *Waker) Gate {
	t.Helper()
	for {
		wait := testgate.Receive(t, waker.waits)
		if wait.Context.Err() == nil {
			return wait
		}
	}
}
