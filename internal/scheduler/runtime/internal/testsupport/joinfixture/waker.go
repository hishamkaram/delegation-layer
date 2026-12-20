package joinfixture

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/pulse"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/testsupport/testgate"
)

// Waker holds a completed production wait until the owner permits its
// return. The loop must join that return before touching a result or exiting.
type Waker struct {
	inner    interface{ Wait(context.Context) error }
	entered  chan context.Context
	returned chan struct{}
	release  <-chan struct{}
	Fault    error
}

func (w Waker) Wait(ctx context.Context) error {
	w.entered <- ctx
	err := w.inner.Wait(ctx)
	close(w.returned)
	<-w.release
	return errors.Join(err, w.Fault)
}

func Fault(t *testing.T) (Waker, func()) {
	t.Helper()
	w, release := New(t)
	t.Cleanup(release)
	w.Fault = errors.New("wake source fault while joining selected result")
	return w, release
}

func New(t *testing.T) (Waker, func()) {
	t.Helper()
	source, err := pulse.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := source.Close(); err != nil {
			t.Error(err)
		}
	})
	gate := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	return Waker{
		inner: source, entered: make(chan context.Context, 1), returned: make(chan struct{}), release: gate,
	}, release
}

func (w Waker) AwaitEntry(t *testing.T) context.Context {
	t.Helper()
	return testgate.Receive(t, w.entered)
}

func (w Waker) AwaitReturn(t *testing.T) {
	t.Helper()
	testgate.Receive(t, w.returned)
}
