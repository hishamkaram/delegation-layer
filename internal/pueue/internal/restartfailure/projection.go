package restartfailure

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// Shutdown asks for positive command settlement only after excluding
// in-flight commands, output overflow, and retained cleanup.
func Shutdown(err error, permitsOrdinaryFailure func(error) bool) error {
	if transport.PendingFrom(err) != nil {
		return restartstate.Pending("daemon_shutdown_pending", err)
	}
	if ordinaryShutdownFailure(err, permitsOrdinaryFailure) {
		return restartstate.ShutdownRetry(err)
	}
	if prooferr.AllErrorCauses(err, exactRuntimeShutdownCancellation) {
		return restartstate.Pending("daemon_shutdown_pending", err)
	}
	return err
}

func exactRuntimeShutdownCancellation(cause error) bool {
	return observationCause(cause) && !errors.Is(cause, protocol.ErrInFlight)
}

func ordinaryShutdownFailure(err error, permitsOrdinaryFailure func(error) bool) bool {
	if transport.PendingFrom(err) != nil || errors.Is(err, protocol.ErrControlLimit) || retainsCleanup(err) {
		return false
	}
	return permitsOrdinaryFailure(err)
}

func Readiness(err error) error {
	if retainsCleanup(err) {
		return err
	}
	// Only these exact observation leaves are safe. A deadline joined with a
	// binding, schema, storage, guard or unknown fault retains that whole fault.
	if prooferr.AllErrorCauses(err, observationCause) {
		return restartstate.Pending("successor_not_ready", err)
	}
	return err
}

func observationCause(cause error) bool {
	return prooferr.ExactCause(cause, context.DeadlineExceeded) ||
		prooferr.ExactCause(cause, context.Canceled) ||
		prooferr.ExactCause(cause, protocol.ErrInFlight)
}

func retainsCleanup(err error) bool {
	return prooferr.AnyErrorNode(err, func(node error) bool {
		_, retained := node.(interface{ RetainsResidentCleanup() })
		return retained
	})
}
