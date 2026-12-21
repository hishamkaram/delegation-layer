package pueue

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/provision"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/statuscache"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"golang.org/x/sys/unix"
)

const (
	privateTaskObservationLockName = "task-observation.lock"
)

// PrivateTaskObservationReady reports whether a published private generation
// has the read-side coordination boundary required by ReconcileStatus. It is
// read-only; a missing lock is repaired only by the lifecycle transition.
func PrivateTaskObservationReady(stateRoot string) (bool, error) {
	if !filepath.IsAbs(stateRoot) || filepath.Clean(stateRoot) != stateRoot {
		return false, protocol.ErrConfiguration
	}
	return provision.LockFilePresent(filepath.Join(stateRoot, privatepath.SupervisorDirectory), privateTaskObservationLockName)
}

// EnsurePrivateTaskObservationWithBootstrapLock provisions task-status
// coordination while the caller owns the private lifecycle transition.
func EnsurePrivateTaskObservationWithBootstrapLock(stateRoot string) error {
	if !filepath.IsAbs(stateRoot) || filepath.Clean(stateRoot) != stateRoot {
		return protocol.ErrConfiguration
	}
	base := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	if err := provision.Base(base); err != nil {
		return err
	}
	return provision.LockFile(base, privateTaskObservationLockName)
}

// ReconcileStatus shares one complete private queue observation among callers
// that overlap the same supervisor generation. Calls that begin after a flight
// was published perform a fresh observation. External supervisors retain the
// exact label-filtered Reconcile behavior.
func (c *Client) ReconcileStatus(ctx context.Context, identity protocol.Identity) (queueobservation.Observation, error) {
	identity = queueobservation.Snapshot(identity)
	unknown := queueobservation.Observation{State: protocol.StateUnknown, Identity: identity}
	if c == nil {
		return unknown, protocol.ErrConfiguration
	}
	unknown.Binding = c.binding
	if ctx == nil {
		return unknown, context.Canceled
	}
	if err := queueobservation.Validate(identity); err != nil {
		return unknown, err
	}
	stateRoot, private := supervisorroot.ForConfig(c.binding.ConfigPath)
	if !private {
		return c.Reconcile(ctx, identity)
	}
	entryFlightID, err := statuscache.ReadFlight(stateRoot, c.runtimeBinding)
	if err != nil {
		return unknown, err
	}
	if c.options.taskObservationEntryObserver != nil {
		c.options.taskObservationEntryObserver()
	}
	snapshot, err := c.observePrivateTaskObservation(ctx, stateRoot, entryFlightID)
	if err != nil {
		unknown.Pending = transport.PendingFrom(err)
		return unknown, err
	}
	return queueobservation.Match(snapshot.Jobs, identity, c.binding)
}

func (c *Client) observePrivateTaskObservation(ctx context.Context, stateRoot string, entryFlightID statuscache.Flight) (queuestatus.QueueSnapshot, error) {
	observationContext, cancel := context.WithTimeout(ctx, c.options.ObservationTimeout)
	defer cancel()
	var snapshot queuestatus.QueueSnapshot
	err := c.withPrivateSupervisorLease(observationContext, func(lockedContext context.Context) error {
		return withPublishedPrivateLock(lockedContext, stateRoot, privateTaskObservationLockName, unix.LOCK_EX, func() error {
			current, err := c.reconcilePrivateTaskObservationLocked(lockedContext, stateRoot, entryFlightID)
			snapshot = current
			return err
		})
	})
	return snapshot, err
}

func (c *Client) reconcilePrivateTaskObservationLocked(ctx context.Context, stateRoot string, entryFlightID statuscache.Flight) (queuestatus.QueueSnapshot, error) {
	if err := c.verify(ctx); err != nil {
		return queuestatus.QueueSnapshot{}, err
	}
	if err := c.verifyPrivateTaskObservationWithLock(ctx, stateRoot); err != nil {
		return queuestatus.QueueSnapshot{}, err
	}
	current, flight, err := statuscache.Read(stateRoot, c.runtimeBinding)
	if err != nil {
		return queuestatus.QueueSnapshot{}, err
	}
	if flight.Reusable(entryFlightID) {
		return current, nil
	}
	current, err = c.snapshotAfterVerify(ctx)
	if err != nil {
		return queuestatus.QueueSnapshot{}, err
	}
	shared, err := statuscache.Encode(c.runtimeBinding, current)
	if err != nil {
		return queuestatus.QueueSnapshot{}, err
	}
	if err = statuscache.Publish(stateRoot, shared); err != nil {
		// The record only spares overlapping callers a second queue read and
		// any caller rebuilds it, so it is not this answer's authority: a
		// failed publication costs the sharing, never the status.
		if discardErr := statuscache.Discard(stateRoot); discardErr != nil {
			return queuestatus.QueueSnapshot{}, errors.Join(err, discardErr)
		}
		c.ReportDiagnostic(fmt.Errorf("delegate: private task observation was not shared: %w", err))
	}
	return current, nil
}
