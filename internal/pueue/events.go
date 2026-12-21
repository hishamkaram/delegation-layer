package pueue

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/configrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/eventinbox"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/eventstore"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/provision"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueidentity"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/pueue/terminalcallback"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"golang.org/x/sys/unix"
)

func withPrivateTerminalEventLock(ctx context.Context, stateRoot string, callback func(string) error) error {
	if callback == nil {
		return protocol.ErrConfiguration
	}
	if ctx == nil {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Terminal-event state is optional for a private root. Provision its lock
	// only on the ticket/event mutation path: generic private-base validation is
	// also used by read-only recovery and must not manufacture callback files.
	base, err := eventstore.Base(stateRoot)
	if err != nil {
		return err
	}
	if err = provision.LockFile(base, eventstore.LockName); err != nil {
		return err
	}
	return withPublishedPrivateLock(ctx, stateRoot, eventstore.LockName, unix.LOCK_EX, func() error {
		base, err := eventstore.Base(stateRoot)
		if err != nil {
			return err
		}
		if err = eventstore.RecoverStages(base); err != nil {
			return err
		}
		return callback(base)
	})
}

// withExistingPrivateTerminalEventLock observes callback state only when a
// ticket/event mutation has already published its lock. A missing lock means
// there can be no durable callback state to consume; callers fall back to
// queue reconciliation without making a read path provision optional files.
func withExistingPrivateTerminalEventLock(ctx context.Context, stateRoot string, mode int, callback func(string) error) (present bool, resultErr error) {
	if callback == nil {
		return false, protocol.ErrConfiguration
	}
	if mode != unix.LOCK_SH && mode != unix.LOCK_EX {
		return false, protocol.ErrConfiguration
	}
	if ctx == nil {
		return false, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	base, err := eventstore.ExistingBase(stateRoot)
	if err != nil {
		return false, err
	}
	present, err = provision.LockFilePresent(base, eventstore.LockName)
	if err != nil || !present {
		return present, err
	}
	resultErr = withPublishedPrivateLock(ctx, stateRoot, eventstore.LockName, mode, func() error {
		return callback(base)
	})
	return present, resultErr
}

func privateTerminalEventsEnabled(ctx context.Context, c *Client) (string, bool, error) {
	if ctx == nil {
		return "", false, context.Canceled
	}
	if c == nil {
		return "", false, protocol.ErrConfiguration
	}
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	stateRoot, private := supervisorroot.ForConfig(c.binding.ConfigPath)
	if !private {
		return "", false, nil
	}
	resolution, err := c.resolution()
	if err != nil {
		return "", false, err
	}
	base := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	resolved, err := configrecord.Read(c.binding.ConfigPath, base, resolution)
	if err != nil {
		return "", false, err
	}
	return stateRoot, terminalcallback.Matches(base, resolved.Daemon.Callback, c.binding), nil
}

// PrivateTerminalEventsEnabled reports whether this client is bound to the
// exact callback contract that can emit terminal events. Legacy
// private roots remain valid and use queue reconciliation as their fallback.
func (c *Client) PrivateTerminalEventsEnabled(ctx context.Context) (bool, error) {
	_, enabled, err := privateTerminalEventsEnabled(ctx, c)
	return enabled, err
}

// RegisterPrivateTerminalEvent opts one row into terminal callback delivery.
// The ticket is written after Pueue assigns its numeric ID and stale payload is
// retired before enqueue.
func (c *Client) RegisterPrivateTerminalEvent(ctx context.Context, id int64) error {
	stateRoot, enabled, err := privateTerminalEventsEnabled(ctx, c)
	if err != nil || !enabled {
		return err
	}
	return withPrivateTerminalEventLock(ctx, stateRoot, func(base string) error {
		return eventstore.Register(base, id)
	})
}

// RegisterPrivateOrdinaryTerminalEvent classifies a newly allocated ordinary
// row by retaining its callback ticket and clearing any event left by a prior
// use of its numeric ID. Callers perform this required step before enqueue
// while holding the queue identity lease.
func (c *Client) RegisterPrivateOrdinaryTerminalEvent(ctx context.Context, id int64) error {
	return c.RegisterPrivateTerminalEvent(ctx, id)
}

// RecordPrivateTerminalObservation publishes the same bounded candidate hint
// when the application has already reconciled an exact ended inspection row.
// It revalidates the immutable inspection identity while queue-ID reuse is
// excluded, then publishes only for that still-current row. The application
// cleanup authorizer must still validate its own durable task evidence before
// Pueue can remove the row.
func (c *Client) RecordPrivateTerminalObservation(ctx context.Context, observation queueobservation.InspectionObservation) (bool, error) {
	if ctx == nil {
		return false, context.Canceled
	}
	if err := validatePrivateTerminalObservation(c, observation); err != nil {
		return false, err
	}
	observation.Identity = queueobservation.SnapshotInspection(observation.Identity)
	stateRoot, enabled, err := privateTerminalEventsEnabled(ctx, c)
	if err != nil || !enabled {
		return false, err
	}
	found, readErr := c.privateTerminalObservationRecorded(ctx, observation.Job.ID)
	if readErr != nil || found {
		return false, readErr
	}
	return c.publishPrivateTerminalObservation(ctx, stateRoot, observation)
}

func validatePrivateTerminalObservation(c *Client, observation queueobservation.InspectionObservation) error {
	if c == nil || !observation.Matched || observation.Binding != c.binding || observation.Job.State != protocol.StateEnded {
		return protocol.ErrConfiguration
	}
	return queueobservation.ValidateInspection(queueobservation.SnapshotInspection(observation.Identity))
}

func (c *Client) privateTerminalObservationRecorded(ctx context.Context, id int64) (bool, error) {
	_, found, err := c.ReadPrivateTerminalEvent(ctx, id)
	return found, err
}

func (c *Client) publishPrivateTerminalObservation(ctx context.Context, stateRoot string, observation queueobservation.InspectionObservation) (bool, error) {
	var published bool
	leaseErr := c.withPrivateSupervisorLease(ctx, func(lockedContext context.Context) error {
		return c.withPrivateQueueIdentityLease(lockedContext, func(identityContext context.Context) error {
			var eventErr error
			published, eventErr = c.publishPrivateTerminalObservationLocked(identityContext, stateRoot, observation)
			return eventErr
		})
	})
	return published, leaseErr
}

func (c *Client) publishPrivateTerminalObservationLocked(ctx context.Context, stateRoot string, observation queueobservation.InspectionObservation) (bool, error) {
	current, reconcileErr := c.reconcileInspectionLocked(ctx, observation.Identity)
	if reconcileErr != nil && current.Pending == nil && errors.Is(reconcileErr, protocol.ErrUnknown) {
		return false, nil
	}
	if reconcileErr != nil {
		return false, reconcileErr
	}
	if !current.Matched {
		return false, nil
	}
	if !queueidentity.SameTerminalJob(observation.Job, current.Job) {
		return false, taskfault.ErrIdentityMismatch
	}
	return writePrivateTerminalObservationEvent(ctx, stateRoot, current.Job)
}

func writePrivateTerminalObservationEvent(ctx context.Context, stateRoot string, job queuestatus.Job) (bool, error) {
	published := false
	err := withPrivateTerminalEventLock(ctx, stateRoot, func(base string) error {
		if writeErr := eventstore.WriteTicket(base, job.ID); writeErr != nil {
			return writeErr
		}
		_, found, readErr := eventstore.Read(base, job.ID)
		if readErr != nil || found {
			return readErr
		}
		if writeErr := eventstore.Write(base, job.ID, job.Succeeded); writeErr != nil {
			return writeErr
		}
		published = true
		return nil
	})
	return published, err
}

// RecordPrivateTerminalEvent is the state-root callback receiver used by the
// fixed delegate-run helper. It writes only a wake-up hint when a prior
// submission created the matching ticket. Callers must reconcile the current
// queue row before treating the callback as terminal evidence.
func RecordPrivateTerminalEvent(ctx context.Context, stateRoot string, id int64, exitCode string) error {
	_, err := recordPrivateTerminalEvent(ctx, stateRoot, id, exitCode)
	return err
}

// RecordPrivateTerminalEventForMaintenance reports whether this callback
// published a durable candidate event. The caller uses that fact only to
// select an event-backed cleanup pass; application journals still own every
// removal decision.
func RecordPrivateTerminalEventForMaintenance(ctx context.Context, stateRoot string, id int64, exitCode string) (bool, error) {
	return recordPrivateTerminalEvent(ctx, stateRoot, id, exitCode)
}

func recordPrivateTerminalEvent(ctx context.Context, stateRoot string, id int64, exitCode string) (bool, error) {
	if ctx == nil {
		return false, context.Canceled
	}
	succeeded, err := terminalcallback.Succeeded(exitCode)
	if err != nil {
		return false, err
	}
	base, err := eventstore.ExistingBase(stateRoot)
	if err != nil {
		return false, err
	}
	// The first unlocked read is intentionally only a fast negative filter.
	// A callback racing ticket publication can miss it, in which case the
	// caller falls back to normal queue reconciliation. A present ticket is
	// rechecked under the event lock before an event is published.
	present, err := eventstore.ReadTicket(base, id)
	if err != nil || !present {
		return false, err
	}
	// Ticket publication provisioned the event lock. A callback enters only that
	// existing lock, so one racing disposal cannot make it recreate the root; a
	// missing lock records nothing and the caller requests a full wake.
	recorded := false
	_, err = withExistingPrivateTerminalEventLock(ctx, stateRoot, unix.LOCK_EX, func(base string) error {
		if recoverErr := eventstore.RecoverStages(base); recoverErr != nil {
			return recoverErr
		}
		lockedPresent, ticketErr := eventstore.ReadTicket(base, id)
		if ticketErr != nil || !lockedPresent {
			return ticketErr
		}
		if writeErr := eventstore.Write(base, id, succeeded); writeErr != nil {
			return writeErr
		}
		recorded = true
		return nil
	})
	return recorded, err
}

// ReadPrivateTerminalEvent reads one event without consuming it. Queue cleanup
// retires the ticket and event only after the exact terminal row is removed.
func (c *Client) ReadPrivateTerminalEvent(ctx context.Context, id int64) (protocol.TerminalEvent, bool, error) {
	stateRoot, enabled, err := privateTerminalEventsEnabled(ctx, c)
	if err != nil || !enabled {
		return protocol.TerminalEvent{}, false, err
	}
	var event protocol.TerminalEvent
	found := false
	lockPresent, err := withExistingPrivateTerminalEventLock(ctx, stateRoot, unix.LOCK_SH, func(base string) error {
		var readErr error
		event, found, readErr = eventstore.Read(base, id)
		return readErr
	})
	if !lockPresent {
		return protocol.TerminalEvent{}, false, err
	}
	return event, found, err
}

// privateTerminalEventWakePending observes the durable callback inbox without
// provisioning its lock or directories. Every entry and record is validated
// before a non-empty inbox is reported.
func privateTerminalEventWakePending(ctx context.Context, stateRoot string) (bool, error) {
	ids, err := privateTerminalEventInboxIDs(ctx, stateRoot)
	if err != nil {
		return false, err
	}
	return len(ids) != 0, nil
}

func privateTerminalEventInboxIDs(ctx context.Context, stateRoot string) (map[int64]struct{}, error) {
	ids := make(map[int64]struct{})
	_, err := withExistingPrivateTerminalEventLock(ctx, stateRoot, unix.LOCK_EX, func(base string) error {
		if recoverErr := eventstore.RecoverStages(base); recoverErr != nil {
			return recoverErr
		}
		var readErr error
		ids, readErr = eventstore.Inbox(base)
		return readErr
	})
	return ids, err
}

// clearPrivateTerminalEventsForAbsentRows retires only event-backed candidate
// IDs that are absent from the supplied full queue snapshot. The caller must
// hold the queue-identity mutation lease; the snapshot is authoritative for
// absence, while application journals remain the only removal authority.
func (c *Client) clearPrivateTerminalEventsForAbsentRows(ctx context.Context, snapshot queuestatus.QueueSnapshot) error {
	stateRoot, enabled, err := privateTerminalEventsEnabled(ctx, c)
	if err != nil || !enabled {
		return err
	}
	present := eventinbox.Index(snapshot)
	return withPrivateTerminalEventLock(ctx, stateRoot, func(base string) error {
		candidateIDs, readErr := eventstore.Inbox(base)
		if readErr != nil {
			return readErr
		}
		staleIDs := present.Stale(candidateIDs)
		if len(staleIDs) == 0 {
			return nil
		}
		return eventstore.Clear(base, staleIDs)
	})
}

// ClearPrivateTerminalEvents resets callback classification after an exact row
// was removed or before a newly allocated numeric ID is enqueued. The shared
// lock closes the callback/classification race.
func (c *Client) ClearPrivateTerminalEvents(ctx context.Context, ids ...int64) error {
	stateRoot, enabled, err := privateTerminalEventsEnabled(ctx, c)
	if err != nil || !enabled || len(ids) == 0 {
		return err
	}
	return withPrivateTerminalEventLock(ctx, stateRoot, func(base string) error {
		return eventstore.Clear(base, ids)
	})
}

// privateTerminalEventJobs selects candidate labels by exact event-backed
// numeric ID during inbox processing, then preserves every row sharing those
// labels so the application can reject ambiguous identities. Full recovery
// exposes the entire current snapshot: a lost candidate hint must not hide
// durable terminal evidence. The application owns every removal decision.
func (c *Client) privateTerminalEventJobs(ctx context.Context, stateRoot string, jobs []queuestatus.Job, eventOnly bool) ([]queuestatus.Job, error) {
	enabled, err := c.PrivateTerminalEventsEnabled(ctx)
	if err != nil {
		return nil, err
	}
	if !enabled || !eventOnly {
		return jobs, nil
	}
	candidateIDs, err := privateTerminalEventInboxIDs(ctx, stateRoot)
	if err != nil {
		return nil, err
	}
	return eventinbox.Candidates(jobs, candidateIDs), nil
}
