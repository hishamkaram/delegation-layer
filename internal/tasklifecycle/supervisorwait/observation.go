// Package supervisorwait handles unresolved supervisor observations within an existing watch.
package supervisorwait

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/admissioncleanup"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/collectionwait"
)

// UncertainOnly excludes concrete faults, including settled cleanup errors.
func UncertainOnly(err error) bool {
	if admissioncleanup.Fault(err) {
		return false
	}
	return prooferr.AllErrorCauses(err, func(candidate error) bool {
		return errors.Is(candidate, queueprotocol.ErrUnknown) || errors.Is(candidate, queueprotocol.ErrInFlight)
	})
}

// Resolve returns hard failures or waits for the pending command within the watch.
// A retained native owner is a concrete cleanup fault even when its underlying
// cause is also a timeout or a normally pending supervisor observation.
func Resolve(ctx context.Context, err error) error {
	if admissioncleanup.Fault(err) {
		return err
	}
	if UncertainOnly(err) {
		return reapSupervisorObservation(ctx, err)
	}
	if collectionwait.DeferredByExpiry(err) {
		return nil
	}
	return err
}

func reapSupervisorObservation(ctx context.Context, err error) error {
	var inFlight *pueue.InFlightError
	if !errors.As(err, &inFlight) || inFlight.Pending == nil {
		return nil
	}
	if ctx == nil {
		return context.Canceled
	}
	select {
	case <-inFlight.Pending.Done():
		return nil
	case <-ctx.Done():
		// The pending supervisor command retains its own process ownership. The
		// collection caller has reached its finite watch boundary, so leave the
		// observation unresolved and let the caller return code 3.
		return nil
	}
}
