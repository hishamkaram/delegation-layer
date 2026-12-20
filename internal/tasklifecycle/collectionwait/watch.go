// Package collectionwait decides when a collection pass can wait and bounds its next poll.
package collectionwait

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/admissioncleanup"
)

// PendingOnly rejects errors that include a cleanup or any concrete fault.
func PendingOnly(err error) bool {
	if admissioncleanup.Fault(err) {
		return false
	}
	return prooferr.AllErrorCauses(err, func(candidate error) bool {
		return prooferr.DecisionIs(candidate, task.ErrNoSeal) || prooferr.DecisionIs(candidate, task.ErrLockBusy)
	})
}

// DeferredByExpiry reports whether a pass's error is only its watch
// ending, which the next pass retries. A failed proof joined with the expiry
// is not deferred: it is reported.
func DeferredByExpiry(err error) bool {
	if errors.Is(err, prooferr.ErrUncertainDurability) {
		return false
	}
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// Expired reports whether the caller's collection watch has ended.
func Expired(watch time.Duration, deadline time.Time) bool {
	return watch <= 0 || time.Now().After(deadline)
}

// Next waits up to the next poll without exceeding the current deadline.
func Next(ctx context.Context, deadline time.Time) bool {
	if ctx.Err() != nil {
		return false
	}
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return false
	}
	if remaining > 20*time.Millisecond {
		remaining = 20 * time.Millisecond
	}
	timer := time.NewTimer(remaining)
	defer func() {
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
	}()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return ctx.Err() == nil && time.Now().Before(deadline)
	}
}
