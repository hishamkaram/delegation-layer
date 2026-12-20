package custodybarrier

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"

	custodyfixture "github.com/hishamkaram/delegation-layer/internal/app/custody/testsupport"
)

// TestBlockedCustodyOwnerJoinsWorkBeforeTeardown holds a step and the owner
// past the watchdog in virtual time. The watchdog fault is reported beside the
// work's own error only after that work has finished, so the stand-in for
// fixture teardown never observes live work. The test's own abort channel,
// registered first and so closed last, frees every goroutine even if the owner
// under test failed to.
func TestBlockedCustodyOwnerJoinsWorkBeforeTeardown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		abort := make(chan struct{})
		t.Cleanup(func() { close(abort) })
		stepDone, ownerDone := make(chan struct{}), make(chan struct{})
		t.Cleanup(func() {
			if !barrierOpen(stepDone) || !barrierOpen(ownerDone) {
				t.Error("work was still active at fixture teardown")
			}
		})
		owner := newBlockedCustodyOwner()
		t.Cleanup(func() {
			if err := owner.close(); !errors.Is(err, custodyfixture.ErrWatchdog) {
				t.Errorf("owner close = %v, want its watchdog fault", err)
			}
		})
		ownerErr, stepErr := errors.New("owner result"), errors.New("step result")
		owner.start(func() error {
			// Held well past the close watchdog, which starts after the step.
			awaitBarrier(owner.gate, abort)
			awaitBarrier(virtualHold(3*custodyfixture.Watchdog, abort), abort)
			close(ownerDone)
			return ownerErr
		})

		stepHold := virtualHold(custodyfixture.Watchdog+time.Second, abort)
		err := owner.runStep("held step", func() error {
			awaitBarrier(owner.gate, abort)
			awaitBarrier(stepHold, abort)
			close(stepDone)
			return stepErr
		})
		if !barrierOpen(stepDone) {
			t.Fatal("the step result returned before the step finished")
		}
		if !errors.Is(err, stepErr) || !errors.Is(err, custodyfixture.ErrWatchdog) {
			t.Fatalf("step = %v, want its own error beside the watchdog fault", err)
		}

		err = owner.close()
		if !barrierOpen(ownerDone) {
			t.Fatal("owner close returned before the owner finished")
		}
		if !errors.Is(err, ownerErr) || !errors.Is(err, custodyfixture.ErrWatchdog) {
			t.Fatalf("owner close = %v, want its own error beside the watchdog fault", err)
		}
		if again := owner.close(); again == nil || again.Error() != err.Error() {
			t.Fatalf("second close = %v, want the same result", again)
		}
	})
}

// virtualHold returns a barrier that opens after delay, or on abort. Inside a
// synctest bubble the delay is virtual.
func virtualHold(delay time.Duration, abort <-chan struct{}) chan struct{} {
	hold := make(chan struct{})
	go func() {
		select {
		case <-time.After(delay):
		case <-abort:
		}
		close(hold)
	}()
	return hold
}

func awaitBarrier(barrier, abort <-chan struct{}) {
	select {
	case <-barrier:
	case <-abort:
	}
}

func barrierOpen(barrier <-chan struct{}) bool {
	select {
	case <-barrier:
		return true
	default:
		return false
	}
}
