package custodybarrier

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	custodyfixture "github.com/hishamkaram/delegation-layer/internal/app/custody/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// Owner owns the lifetime of the elected owner held at its
// custody barrier and of every step run while it is held. The barrier opens
// once; close joins the owner, and every started step is joined before its
// result is returned, so no fixture teardown can run while either is active.
type Owner struct {
	entered  chan struct{}
	gate     chan struct{}
	release  func()
	finished chan struct{}
	err      error
	close    func() error
}

func newBlockedCustodyOwner() *Owner {
	owner := &Owner{entered: make(chan struct{}), gate: make(chan struct{}), finished: make(chan struct{})}
	owner.release = sync.OnceFunc(func() { close(owner.gate) })
	owner.close = sync.OnceValue(owner.join)
	return owner
}

// start runs the owner body; the caller registers close before it starts.
func (o *Owner) start(run func() error) {
	go func() {
		o.err = run()
		close(o.finished)
	}()
}

// join opens the barrier and waits for the owner's own return. A watchdog
// fault is reported only after the owner has finished.
func (o *Owner) join() error {
	o.release()
	select {
	case <-o.finished:
		return o.err
	case <-time.After(custodyfixture.Watchdog):
		<-o.finished
		return errors.Join(o.err, fmt.Errorf("%w: elected owner outlived its opened custody barrier", custodyfixture.ErrWatchdog))
	}
}

// runStep runs one step that must answer while custody is held. When the
// watchdog fires it opens the barrier so the step can finish, and still joins
// the step before returning its own error beside the watchdog fault.
func (o *Owner) runStep(step string, run func() error) error {
	done := make(chan error, 1)
	go func() { done <- run() }()
	select {
	case err := <-done:
		return err
	case <-time.After(custodyfixture.Watchdog):
		o.release()
		return errors.Join(<-done, fmt.Errorf("%w: %s waited for the blocked custody phase", custodyfixture.ErrWatchdog, step))
	}
}

func RequireReturns(t *testing.T, owner *Owner, step string, run func() error) {
	t.Helper()
	if err := owner.runStep(step, run); err != nil {
		t.Fatalf("%s while custody was blocked: %v", step, err)
	}
}

func Install(options *pueue.Options) *Owner {
	canonical := options.PrivateTerminalCustodyReleaser
	owner := newBlockedCustodyOwner()
	var enter sync.Once
	options.PrivateTerminalCustodyReleaser = func(ctx context.Context, stateRoot string, supervisor supervisorref.SupervisorRef, scope pueue.PrivateTerminalCustodyScope) error {
		if scope.Full {
			enter.Do(func() { close(owner.entered) })
			<-owner.gate
		}
		return canonical(ctx, stateRoot, supervisor, scope)
	}
	return owner
}

func (owner *Owner) Start(t *testing.T, run func() error) {
	t.Helper()
	t.Cleanup(func() {
		if err := owner.close(); err != nil {
			t.Error(err)
		}
	})
	owner.start(run)
	select {
	case <-owner.entered:
	case <-time.After(custodyfixture.Watchdog):
		t.Fatal("the elected owner never entered its full custody phase")
	}
}

func (o *Owner) Close() error { return o.close() }
