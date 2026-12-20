package stop

import (
	"errors"
	"testing"
	"testing/synctest"
)

type pendingStopLifetimeOwner struct {
	pending <-chan struct{}
	entered chan struct{}
}

func (owner *pendingStopLifetimeOwner) Release() error {
	select {
	case <-owner.pending:
	default:
		return errors.New("lifetime fence released before the supervisor stop settled")
	}
	close(owner.entered)
	return nil
}

func TestReleaseLifetimeOwnerWaitsForPendingSupervisorStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pending := make(chan struct{})
		owner := &pendingStopLifetimeOwner{pending: pending, entered: make(chan struct{})}
		done := make(chan error, 1)
		go func() {
			done <- releaseLifetimeOwnerAfterPending(pending, owner)
		}()

		pendingClosed := false
		defer func() {
			if !pendingClosed {
				close(pending)
			}
			synctest.Wait()
		}()

		synctest.Wait()
		select {
		case err := <-done:
			t.Fatalf("lifetime owner release returned before stop settlement: %v", err)
		case <-owner.entered:
			t.Fatal("lifetime owner release entered before stop settlement")
		default:
		}

		close(pending)
		pendingClosed = true
		synctest.Wait()
		select {
		case <-owner.entered:
		default:
			t.Fatal("lifetime owner release did not enter after stop settlement")
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}
