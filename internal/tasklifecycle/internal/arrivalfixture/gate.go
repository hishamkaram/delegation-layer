package arrivalfixture

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
)

// Each gate owns its arrival count and closes ready once all callers reach
// the real lifecycle boundary. The parent joins every caller before cleanup.
type Gate struct {
	ctx       context.Context
	remaining atomic.Int32
	ready     chan struct{}
}

func NewGate(ctx context.Context, count int32) *Gate {
	gate := &Gate{ctx: ctx, ready: make(chan struct{})}
	gate.remaining.Store(count)
	return gate
}

func (gate *Gate) Wait() error {
	remaining := gate.remaining.Add(-1)
	if remaining < 0 {
		return errors.New("dispatch fixture boundary entered more than once per caller")
	}
	if remaining == 0 {
		close(gate.ready)
	}
	select {
	case <-gate.ready:
		return nil
	case <-gate.ctx.Done():
		return fmt.Errorf("dispatch fixture boundary missing %d callers: %w", gate.remaining.Load(), gate.ctx.Err())
	}
}

func (gate *Gate) Remaining() int32 { return gate.remaining.Load() }
