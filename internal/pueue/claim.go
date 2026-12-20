package pueue

import (
	"context"
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/inspectionpermit"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/stagedrow"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/workerlaunch"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// InspectionSubmissionClaim claims the create-once submission authority and
// returns its permit. ErrAlreadySubmitted reports an earlier claim.
type InspectionSubmissionClaim func(context.Context) (InspectionSubmissionPermit, error)

// SubmitInspectionStagedWithClaim performs one managed staged inspection
// submission, only after the root and worker are validated, the binding is
// fresh and the recorded group is proven ready. It runs the application
// generation gate, the submission claim and the staged inspection commit
// under one verified supervisor-generation lease. The claim runs only after
// the gate and the staged capability are proven and the queue identity lease
// is held, immediately before the add starts: a gate or lease that cannot be
// obtained leaves no claim, so a retry repeats the proof. A nil gate is
// described on SubmissionGate.
func (c *Client) SubmitInspectionStagedWithClaim(ctx context.Context, claim InspectionSubmissionClaim, identity protocol.InspectionIdentity, launch protocol.Launch, gate SubmissionGate, commit InspectionObservationCommit) (queueobservation.InspectionObservation, error) {
	return c.submitInspectionStaged(ctx, claim, identity, launch, false, gate, commit)
}

// SubmitConcurrentInspectionStagedWithClaim performs the same staged protocol
// in the private supervisor's already-configured default group. Its completed
// add response is the task-specific submission receipt, so this path
// deliberately avoids a queue-wide status snapshot. It does not establish
// worker completion: the application still requires independently recorded
// terminal evidence.
func (c *Client) SubmitConcurrentInspectionStagedWithClaim(ctx context.Context, claim InspectionSubmissionClaim, identity protocol.InspectionIdentity, launch protocol.Launch, gate SubmissionGate, commit InspectionObservationCommit) (queueobservation.InspectionObservation, error) {
	return c.submitInspectionStaged(ctx, claim, identity, launch, true, gate, commit)
}

// claimInspectionSubmission makes the claim and checks that its permit
// belongs to this identity and supervisor before the add consumes it.
func claimInspectionSubmission(ctx context.Context, claim InspectionSubmissionClaim, identity protocol.InspectionIdentity, binding supervisorref.SupervisorRef) (InspectionSubmissionPermit, error) {
	permit, err := claim(ctx)
	if err != nil {
		return nil, err
	}
	if permit == nil {
		return nil, task.ErrInvalidPermit
	}
	if err = inspectionpermit.ValidateSubmission(permit, identity, binding); err != nil {
		return nil, err
	}
	return permit, nil
}

func (c *Client) submitInspectionStaged(ctx context.Context, claim InspectionSubmissionClaim, identity protocol.InspectionIdentity, launch protocol.Launch, concurrent bool, gate SubmissionGate, commit InspectionObservationCommit) (queueobservation.InspectionObservation, error) {
	identity = queueobservation.SnapshotInspection(identity)
	if c == nil {
		return queueobservation.InspectionObservation{Identity: identity}, protocol.ErrConfiguration
	}
	unknown := queueobservation.InspectionObservation{Binding: c.binding, Identity: identity}
	if commit == nil {
		return unknown, protocol.ErrConfiguration
	}
	controlContext, cancel, controlErr := c.privateControlContext(ctx)
	if controlErr != nil {
		return unknown, controlErr
	}
	defer cancel()
	identityErr := queueobservation.ValidateInspection(identity)
	if identityErr != nil {
		return unknown, identityErr
	}
	if claim == nil {
		return unknown, task.ErrInvalidPermit
	}
	launchErr := workerlaunch.Validate(launch, identity.RootID)
	if launchErr != nil {
		return unknown, launchErr
	}
	if concurrent {
		concurrentErr := inspectionpermit.ValidateConcurrent(c.binding.ConfigPath, identity, launch)
		if concurrentErr != nil {
			return unknown, concurrentErr
		}
	}
	var observation queueobservation.InspectionObservation
	var submissionErr error
	leaseErr := c.withPrivateSupervisorLease(controlContext, func(lockedContext context.Context) error {
		observation, submissionErr = c.submitInspectionStagedLocked(lockedContext, claim, identity, launch, concurrent, gate, commit)
		return submissionErr
	})
	if observation.Binding.ConfigPath == "" {
		observation = unknown
	}
	return observation, leaseErr
}

func (c *Client) submitInspectionStagedLocked(ctx context.Context, claim InspectionSubmissionClaim, identity protocol.InspectionIdentity, launch protocol.Launch, concurrent bool, gate SubmissionGate, commit InspectionObservationCommit) (queueobservation.InspectionObservation, error) {
	unknown := queueobservation.InspectionObservation{Binding: c.binding, Identity: identity}
	if err := c.verify(ctx); err != nil {
		unknown.Pending = transport.PendingFrom(err)
		return unknown, err
	}
	if !concurrent {
		snapshot, err := c.snapshotAfterVerify(ctx)
		if err != nil {
			unknown.Pending = transport.PendingFrom(err)
			return unknown, err
		}
		if err := queueobservation.ValidateGroup(snapshot, identity); err != nil {
			return unknown, err
		}
	}
	runnerArguments := workerlaunch.Inspection(launch, identity)
	arguments := []string{"add", "--escape", "--stashed", "--group", identity.Group(), "--label", identity.Label(), "--print-task-id", "--"}
	var observation queueobservation.InspectionObservation
	pending, err := c.addStagedAfterGate(ctx, gate, append(arguments, runnerArguments...), stagedAddSteps{
		// The guard is claimed in the add's final pre-start callback: a
		// lease that cannot be acquired leaves it unclaimed, and a claimed
		// guard is followed only by this add.
		consume: func(lockedContext context.Context) error {
			permit, claimErr := claimInspectionSubmission(lockedContext, claim, identity, c.binding)
			if claimErr != nil {
				return claimErr
			}
			return permit.ConsumeInspectionSubmission()
		},
		receipt: func(lockedContext context.Context, id int64) error {
			identity.NumericTaskID = &id
			var observationErr error
			observation, observationErr = stagedrow.Inspection(identity, c.binding, id)
			if observationErr != nil {
				return errors.Join(ErrSubmissionUncertain, observationErr)
			}
			observation.TerminalEventRegistrationKnown, observation.TerminalEventRegistered = c.registerStagedInspectionTerminalEvent(lockedContext, id)
			return commit(observation)
		},
		enqueue: c.enqueueStaged,
	})
	if err != nil {
		if !observation.Matched {
			unknown.Pending = pending
			return unknown, err
		}
		observation.Pending = transport.PendingFrom(err)
		return observation, err
	}
	return observation, nil
}

func (c *Client) requireStagedLaunchCapability(ctx context.Context, authorization SubmissionAuthorization) error {
	if authorization.StagedLaunchCapability == nil {
		_, err := c.stagedLaunchCapabilityLocked(ctx)
		return err
	}
	capability := *authorization.StagedLaunchCapability
	if !capability.AddStashed || !capability.EnqueueByID {
		return ErrStagedCapability
	}
	return nil
}

// RecoverInspectionStagedWithGate revalidates an exact inspection identity and
// numeric row as StateStashed before rerunning the application commit and
// enqueueing only that numeric ID. Application generation and
// staged-capability authorization are evaluated under the same lease. Already
// scheduled rows remain unknown to this API; only the application can accept
// them from a durable exact receipt. A nil gate is described on SubmissionGate.
func (c *Client) RecoverInspectionStagedWithGate(ctx context.Context, identity protocol.InspectionIdentity, numericTaskID int64, gate SubmissionGate, commit InspectionObservationCommit) (queueobservation.InspectionObservation, error) {
	if c == nil {
		return queueobservation.InspectionObservation{Identity: identity}, protocol.ErrConfiguration
	}
	identity, err := stagedrow.InspectionIdentityWithID(identity, numericTaskID)
	if err != nil {
		return queueobservation.InspectionObservation{Identity: identity, Binding: c.binding}, err
	}
	staged, err := stagedrow.Inspection(identity, c.binding, numericTaskID)
	if err != nil {
		return staged, err
	}
	return c.commitInspectionStagedObservation(ctx, staged, gate, commit)
}

func (c *Client) commitInspectionStagedObservation(ctx context.Context, staged queueobservation.InspectionObservation, gate SubmissionGate, commit InspectionObservationCommit) (queueobservation.InspectionObservation, error) {
	if c == nil {
		return staged, protocol.ErrConfiguration
	}
	if commit == nil {
		return staged, protocol.ErrConfiguration
	}
	validationErr := stagedrow.ValidateInspection(staged, c.binding)
	if validationErr != nil {
		return staged, validationErr
	}
	controlContext, cancel, controlErr := c.privateControlContext(ctx)
	if controlErr != nil {
		return staged, controlErr
	}
	defer cancel()
	result := staged
	leaseErr := c.withPrivateSupervisorLease(controlContext, func(lockedContext context.Context) error {
		var commitErr error
		result, commitErr = c.commitInspectionStagedObservationLocked(lockedContext, staged, gate, commit)
		return commitErr
	})
	return result, leaseErr
}

func (c *Client) commitInspectionStagedObservationLocked(ctx context.Context, staged queueobservation.InspectionObservation, gate SubmissionGate, commit InspectionObservationCommit) (queueobservation.InspectionObservation, error) {
	result := staged
	if verifyErr := c.verify(ctx); verifyErr != nil {
		result.Pending = transport.PendingFrom(verifyErr)
		return result, verifyErr
	}
	authorization, gateErr := c.checkSubmissionGate(ctx, gate)
	if gateErr != nil {
		return result, gateErr
	}
	if capabilityErr := c.requireStagedLaunchCapability(ctx, authorization); capabilityErr != nil {
		result.Pending = transport.PendingFrom(capabilityErr)
		return result, capabilityErr
	}
	return c.commitInspectionStagedObservationWithQueueIdentityMutation(ctx, staged, commit)
}

func (c *Client) commitInspectionStagedObservationWithQueueIdentityMutation(ctx context.Context, staged queueobservation.InspectionObservation, commit InspectionObservationCommit) (queueobservation.InspectionObservation, error) {
	result := staged
	leaseErr := c.withPrivateQueueIdentityMutation(ctx, func(identityContext context.Context) error {
		current, reconcileErr := c.reconcileInspectionLocked(identityContext, staged.Identity)
		result = current
		if reconcileErr != nil {
			return reconcileErr
		}
		if current.Job.State != protocol.StateStashed {
			return protocol.ErrUnknown
		}
		current.TerminalEventRegistrationKnown, current.TerminalEventRegistered = c.registerStagedInspectionTerminalEvent(identityContext, current.Job.ID)
		result = current
		if commitErr := commit(current); commitErr != nil {
			return commitErr
		}
		if enqueueErr := c.enqueueStaged(identityContext, current.Job.ID); enqueueErr != nil {
			result.Pending = transport.PendingFrom(enqueueErr)
			return enqueueErr
		}
		return nil
	})
	return result, leaseErr
}

// registerStagedInspectionTerminalEvent runs after the exact Stashed row is
// known and before the application callback. Once the row is exact, known is
// true even when registration is disabled or fails; registered is then false
// and polling is the safe fallback. This matches the existing inspection
// submission contract.
func (c *Client) registerStagedInspectionTerminalEvent(ctx context.Context, id int64) (known, registered bool) {
	known = true
	enabled, err := c.PrivateTerminalEventsEnabled(ctx)
	if err != nil {
		c.ReportDiagnostic(fmt.Errorf("delegate: staged terminal event registration deferred: %w", err))
		return known, false
	}
	if !enabled {
		return known, false
	}
	if err := c.RegisterPrivateTerminalEvent(ctx, id); err != nil {
		c.ReportDiagnostic(fmt.Errorf("delegate: staged terminal event registration deferred: %w", err))
		return known, false
	}
	return known, true
}
