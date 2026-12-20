package pueue

import (
	"context"
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/pueue/commandstatus"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/commandclass"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/inspectionpermit"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// InspectionGroupPermit is the narrow authority for creating one derived
// inspection group. The action-specific consume method prevents a submission
// or stop permit from being accepted at this boundary. Identity and binding
// come from the durable journal permit, never from caller-selected values.
type InspectionGroupPermit interface {
	ConsumeInspectionGroup() error
	InspectionGroupRootID() string
	InspectionGroupSupervisor() supervisorref.SupervisorRef
}

// InspectionSubmissionPermit is the narrow authority for admitting one
// inspection worker. Its immutable root/task identity and supervisor binding
// are checked before any fresh supervisor observation.
type InspectionSubmissionPermit interface {
	ConsumeInspectionSubmission() error
	inspectionpermit.Submission
}

// InspectionStopPermit is the narrow authority for routing one already-bound
// inspection target. The numeric target accessor must return an owned copy so
// callers cannot mutate the permit between validation and command execution.
type InspectionStopPermit interface {
	ConsumeInspectionStop() error
	inspectionpermit.Stop
}

// InspectionObservationCommit is application-owned acceptance logic. Pueue
// only guarantees that the callback runs while the inspected supervisor
// generation is held under its verified shared lease.
type InspectionObservationCommit func(queueobservation.InspectionObservation) error

// Snapshot verifies the pinned binding, then obtains and parses one complete
// status JSON response. The command remains owned by the process observer if
// the caller's finite observation expires.
func (c *Client) Snapshot(ctx context.Context) (queuestatus.QueueSnapshot, error) {
	if err := c.verify(ctx); err != nil {
		return queuestatus.QueueSnapshot{}, err
	}
	return c.snapshotAfterVerify(ctx)
}

func (c *Client) snapshotAfterVerify(ctx context.Context, query ...string) (queuestatus.QueueSnapshot, error) {
	return c.snapshotAfterVerifyCompletion(ctx, false, query...)
}

// snapshotAfterVerifySettled is reserved for asynchronous maintenance that
// already owns an admitted command through natural completion. Interactive
// observations keep snapshotAfterVerify's finite-return behavior.
func (c *Client) snapshotAfterVerifySettled(ctx context.Context, query ...string) (queuestatus.QueueSnapshot, error) {
	return c.snapshotAfterVerifyCompletion(ctx, true, query...)
}

func (c *Client) snapshotAfterVerifyCompletion(ctx context.Context, settle bool, query ...string) (queuestatus.QueueSnapshot, error) {
	args := append([]string{"status", "--json"}, query...)
	result, err := c.command(ctx, nil, args...)
	if settle {
		if pending := transport.PendingFrom(err); pending != nil {
			result, err = transport.AwaitPending(ctx, pending)
		}
	}
	if err != nil {
		if commandclass.CallerInterrupted(ctx, err) {
			return queuestatus.QueueSnapshot{}, err
		}
		if transport.PendingFrom(err) != nil {
			// Same leaves as the join below; records that this uncertainty
			// exists only because the status command is still running.
			return queuestatus.QueueSnapshot{}, &pendingSnapshotError{cause: err}
		}
		return queuestatus.QueueSnapshot{}, errors.Join(protocol.ErrUnknown, err)
	}
	return commandstatus.Snapshot(result, c.runtimeBinding.ObservedVersion)
}

// CreateInspectionGroup creates exactly one derived group after static root
// validation and fresh binding verification. Existing groups are never edited;
// the caller separately reconciles the resulting snapshot.
func (c *Client) CreateInspectionGroup(ctx context.Context, permit InspectionGroupPermit, rootID string) (CommandResult, error) {
	if permit == nil {
		return CommandResult{}, task.ErrInvalidPermit
	}
	if err := recordid.ValidateRootID(rootID); err != nil {
		return CommandResult{}, err
	}
	if permit.InspectionGroupRootID() != rootID {
		return CommandResult{}, taskfault.ErrIdentityMismatch
	}
	if err := inspectionpermit.Supervisor(permit.InspectionGroupSupervisor(), c.binding); err != nil {
		return CommandResult{}, err
	}
	if err := c.verify(ctx); err != nil {
		return CommandResult{}, err
	}
	return c.command(ctx, permit.ConsumeInspectionGroup, "group", "add", "--parallel", "1", protocol.InspectionGroup(rootID))
}

// ReconcileInspection positively identifies exactly one worker in the
// recorded running group. Duplicate, stale, malformed or
// unknown rows remain unknown.
func (c *Client) ReconcileInspection(ctx context.Context, identity protocol.InspectionIdentity) (queueobservation.InspectionObservation, error) {
	return c.ReconcileInspectionWithLease(ctx, identity, nil)
}

// ReconcileInspectionWithLease reconciles one inspection and, when supplied,
// runs the application commit callback before releasing the verified
// supervisor-generation lease.
func (c *Client) ReconcileInspectionWithLease(ctx context.Context, identity protocol.InspectionIdentity, commit InspectionObservationCommit) (queueobservation.InspectionObservation, error) {
	identity = queueobservation.SnapshotInspection(identity)
	unknown := queueobservation.InspectionObservation{Binding: c.binding, Identity: identity}
	if validationErr := queueobservation.ValidateInspection(identity); validationErr != nil {
		return unknown, validationErr
	}
	var observation queueobservation.InspectionObservation
	err := c.withPrivateSupervisorLease(ctx, func(lockedContext context.Context) error {
		var reconcileErr error
		observation, reconcileErr = c.reconcileInspectionLocked(lockedContext, identity)
		if reconcileErr != nil || commit == nil {
			return reconcileErr
		}
		return commit(observation)
	})
	if observation.Binding.ConfigPath == "" {
		observation = unknown
	}
	if observation.Pending == nil {
		observation.Pending = transport.PendingFrom(err)
	}
	return observation, err
}

// AwaitInspectionObservation consumes the result of an exact status command
// retained by ReconcileInspection. It never launches another control command.
func (c *Client) AwaitInspectionObservation(ctx context.Context, identity protocol.InspectionIdentity, pending *Pending) (queueobservation.InspectionObservation, error) {
	return c.AwaitInspectionObservationWithLease(ctx, identity, pending, nil)
}

// AwaitInspectionObservationWithLease consumes a retained exact status result
// and, when supplied, runs the application commit callback before releasing
// the verified supervisor-generation lease.
func (c *Client) AwaitInspectionObservationWithLease(ctx context.Context, identity protocol.InspectionIdentity, pending *Pending, commit InspectionObservationCommit) (queueobservation.InspectionObservation, error) {
	identity = queueobservation.SnapshotInspection(identity)
	unknown := queueobservation.InspectionObservation{Identity: identity}
	if c == nil {
		return unknown, protocol.ErrConfiguration
	}
	unknown.Binding = c.binding
	if validationErr := queueobservation.ValidateInspection(identity); validationErr != nil {
		return unknown, validationErr
	}
	if !c.matchesInspectionPending(identity, pending) {
		return unknown, fmt.Errorf("%w: pending status observation does not match inspection generation", taskfault.ErrIdentityMismatch)
	}
	result, err := transport.AwaitPending(ctx, pending)
	err = commandstatus.ObservationError(err)
	if err != nil {
		unknown.Pending = transport.PendingFrom(err)
		return unknown, errors.Join(protocol.ErrUnknown, err)
	}
	var observation queueobservation.InspectionObservation
	err = c.withPrivateSupervisorLease(ctx, func(lockedContext context.Context) error {
		if verifyErr := c.verify(lockedContext); verifyErr != nil {
			return verifyErr
		}
		_, version, _ := pending.StatusIdentity()
		snapshot, snapshotErr := commandstatus.Snapshot(result, version)
		if snapshotErr != nil {
			return errors.Join(protocol.ErrUnknown, commandstatus.ErrStatusOperational, snapshotErr)
		}
		observation, snapshotErr = queueobservation.MatchInspection(snapshot, identity, c.binding)
		if snapshotErr != nil || commit == nil {
			return snapshotErr
		}
		return commit(observation)
	})
	if observation.Binding.ConfigPath == "" {
		observation = unknown
	}
	return observation, err
}

// CommitInspectionObservation runs application acceptance for a previously
// matched observation while holding a freshly verified generation lease. It
// does not reread the queue; the cached observation remains authoritative only
// while its recorded binding is still the active generation.
func (c *Client) CommitInspectionObservation(ctx context.Context, observation queueobservation.InspectionObservation, commit InspectionObservationCommit) error {
	if c == nil || commit == nil {
		return protocol.ErrConfiguration
	}
	if !observation.Matched || observation.Binding != c.binding {
		return taskfault.ErrIdentityMismatch
	}
	return c.withPrivateSupervisorLease(ctx, func(lockedContext context.Context) error {
		if err := c.verify(lockedContext); err != nil {
			return err
		}
		if observation.Binding != c.binding {
			return taskfault.ErrIdentityMismatch
		}
		return commit(observation)
	})
}

func (c *Client) matchesInspectionPending(identity protocol.InspectionIdentity, pending *Pending) bool {
	if pending == nil {
		return false
	}
	want := []string{
		c.runtimeBinding.ClientExecutable,
		"-c", c.runtimeBinding.ConfigPath,
		"status", "--json", "label=" + identity.Label(),
	}
	binding, version, ok := pending.StatusIdentity()
	return ok && binding == c.runtimeBinding &&
		version == c.runtimeBinding.ObservedVersion && pending.MatchesArgs(want)
}

// reconcileInspectionLocked reconciles one inspection task while the caller
// holds the private supervisor lease or bootstrap lock. Keeping this separate
// lets the public method retain a lease for an in-flight status command without
// nesting a shared lease under an existing exclusive transition.
func (c *Client) reconcileInspectionLocked(ctx context.Context, identity protocol.InspectionIdentity) (queueobservation.InspectionObservation, error) {
	identity = queueobservation.SnapshotInspection(identity)
	unknown := queueobservation.InspectionObservation{Binding: c.binding, Identity: identity}
	if validationErr := queueobservation.ValidateInspection(identity); validationErr != nil {
		return unknown, validationErr
	}
	if err := c.verify(ctx); err != nil {
		unknown.Pending = transport.PendingFrom(err)
		return unknown, err
	}
	snapshot, err := c.snapshotAfterVerify(ctx, "label="+identity.Label())
	if err != nil {
		unknown.Pending = transport.PendingFrom(err)
		return unknown, err
	}
	return queueobservation.MatchInspection(snapshot, identity, c.binding)
}

// StopInspection routes one saved inspection target to remove or kill after a
// fresh exact reconciliation. Ended workers are a no-op; uncertain routing
// consumes no new authority and never broadens to a group action.
func (c *Client) StopInspection(ctx context.Context, permit InspectionStopPermit, identity protocol.InspectionIdentity) (StopResult, error) {
	identity = queueobservation.SnapshotInspection(identity)
	return c.withPrivateStop(ctx, func(controlContext context.Context) (StopResult, error) {
		return c.stopInspectionLocked(controlContext, permit, identity)
	})
}

func (c *Client) stopInspectionLocked(ctx context.Context, permit InspectionStopPermit, identity protocol.InspectionIdentity) (StopResult, error) {
	result := StopResult{ObservedState: protocol.StateUnknown}
	if permit == nil {
		return result, task.ErrInvalidPermit
	}
	identity = queueobservation.SnapshotInspection(identity)
	if err := queueobservation.ValidateInspection(identity); err != nil {
		return result, err
	}
	result.Requested = true
	if identity.NumericTaskID == nil {
		return result, fmt.Errorf("%w: inspection stop has no saved numeric target", protocol.ErrUnknown)
	}
	if err := inspectionpermit.ValidateStop(permit, identity, c.binding); err != nil {
		return result, err
	}
	id := *identity.NumericTaskID
	result.NumericTaskID = &id
	observation, err := settlePendingControlObservation(c, ctx, func(controlContext context.Context) (queueobservation.InspectionObservation, error) {
		return c.reconcileInspectionLocked(controlContext, identity)
	})
	result.Pending = transport.PendingFrom(err)
	result.InFlight = result.Pending != nil
	if err != nil {
		return result, err
	}
	result.Matched, result.ObservedState = observation.Matched, observation.Job.State
	if !observation.Matched {
		return result, protocol.ErrUnknown
	}
	return c.stopInspectionMatched(ctx, permit, result)
}

// Inspection removals must retire the event registration before the queue ID
// becomes reusable. The exclusive lease surrounds both effects.
func (c *Client) stopInspectionMatched(ctx context.Context, permit InspectionStopPermit, result StopResult) (StopResult, error) {
	return c.applyMatchedStop(ctx, result, func() error { return permit.ConsumeInspectionStop() }, c.ClearPrivateTerminalEvents)
}
