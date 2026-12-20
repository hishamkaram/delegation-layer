//go:build linux

package proccensus

import (
	"context"
	"fmt"
	"sync"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/procstat"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

type scanCall struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int
	entries []procstat.Record
	err     error
}

// Broker owns one in-flight immutable /proc census. It keeps
// no completed cache: concurrent scopes may share the same observation, while
// every later observation starts fresh. The last departing waiter cancels the
// scan so an expired lifecycle operation leaves no detached census work.
type Broker struct {
	mu     sync.Mutex
	active *scanCall
	scan   func(context.Context) ([]procstat.Record, error)
}

func New(scan func(context.Context) ([]procstat.Record, error)) *Broker {
	return &Broker{scan: scan}
}

func (b *Broker) Observe(ctx context.Context) ([]procstat.Record, error) {
	if ctx == nil {
		return nil, scopeerr.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if b == nil || b.scan == nil {
		return nil, fmt.Errorf("%w: Linux process census is unavailable", scopeerr.ErrUnverifiableLaunch)
	}

	b.mu.Lock()
	call := b.active
	if call == nil {
		// A shared scan outlives any one observer, while release cancels it when
		// the final observer leaves. Keep caller values without inheriting that
		// observer's cancellation.
		scanCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		call = &scanCall{done: make(chan struct{}), cancel: cancel}
		b.active = call
		go b.run(call, scanCtx)
	}
	call.waiters++
	b.mu.Unlock()

	select {
	case <-call.done:
		entries, err := clone(call.entries), call.err
		b.release(call)
		return entries, err
	default:
	}
	select {
	case <-call.done:
		entries, err := clone(call.entries), call.err
		b.release(call)
		return entries, err
	case <-ctx.Done():
		b.release(call)
		return nil, ctx.Err()
	}
}

func (b *Broker) run(call *scanCall, ctx context.Context) {
	entries, err := b.scan(ctx)
	b.mu.Lock()
	call.entries = clone(entries)
	call.err = err
	if b.active == call {
		b.active = nil
	}
	close(call.done)
	call.cancel()
	b.mu.Unlock()
}

func (b *Broker) release(call *scanCall) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if call.waiters > 0 {
		call.waiters--
	}
	if b.active == call && call.waiters == 0 {
		// The call is no longer joinable once its final observer has left. Clear
		// the owner before canceling it so a new observer cannot inherit the
		// canceled call while its scan goroutine is unwinding.
		b.active = nil
		call.cancel()
	}
}

func clone(entries []procstat.Record) []procstat.Record {
	return append([]procstat.Record(nil), entries...)
}
