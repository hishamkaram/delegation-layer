package waitfixture

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func Await[T any](t *testing.T, channel <-chan T) T {
	t.Helper()
	select {
	case value := <-channel:
		return value
	case <-time.After(hanglimit.Duration):
		t.Fatal("timed out waiting for pulse ownership gate")
	}
	var zero T
	return zero
}

func Context(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	t.Cleanup(cancel)
	return ctx
}

type Observed struct {
	context.Context
	Entered chan struct{}
	once    sync.Once
}

func (c *Observed) Done() <-chan struct{} {
	c.once.Do(func() { close(c.Entered) })
	return c.Context.Done()
}
