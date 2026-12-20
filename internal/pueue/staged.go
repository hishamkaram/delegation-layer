package pueue

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/stagedhelp"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/stagedrow"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/workerlaunch"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// SubmissionCommit is application-owned durable acceptance for one exact
// staged ordinary submission. Pueue invokes it while the verified supervisor
// generation lease is held and before the row is made schedulable.
type SubmissionCommit func(queueobservation.Observation) error

// StagedLaunchCapability records the behavior required by the staged API.
// ObservedVersion is intentionally absent: staged admission depends on the
// command surface, not a release string.
type StagedLaunchCapability struct {
	AddStashed  bool `json:"add_stashed"`
	EnqueueByID bool `json:"enqueue_by_id"`
}

// StagedLaunchCapability observes the add --stashed and enqueue-by-ID help
// surfaces under the caller's verified supervisor-generation lease.
func (c *Client) StagedLaunchCapability(ctx context.Context) (StagedLaunchCapability, error) {
	if c == nil {
		return StagedLaunchCapability{}, protocol.ErrConfiguration
	}
	controlContext, cancel, controlErr := c.privateControlContext(ctx)
	if controlErr != nil {
		return StagedLaunchCapability{}, controlErr
	}
	defer cancel()
	var capability StagedLaunchCapability
	var capabilityErr error
	leaseErr := c.withPrivateSupervisorLease(controlContext, func(lockedContext context.Context) error {
		verifyErr := c.verify(lockedContext)
		if verifyErr != nil {
			return verifyErr
		}
		capability, capabilityErr = c.stagedLaunchCapabilityLocked(lockedContext)
		return capabilityErr
	})
	return capability, leaseErr
}

// SupportsStagedLaunch is a boolean projection of StagedLaunchCapability for
// callers that only need an admission gate.
func (c *Client) SupportsStagedLaunch(ctx context.Context) (bool, error) {
	capability, err := c.StagedLaunchCapability(ctx)
	return err == nil && capability.AddStashed && capability.EnqueueByID, err
}

// StagedLaunchCapabilityWithBootstrapLock observes the staged command surface
// while the caller owns WithBootstrapLock for stateRoot. This lets the
// application publish one exact-generation capability receipt without nesting
// a shared generation lease under its exclusive transition.
func (c *Client) StagedLaunchCapabilityWithBootstrapLock(ctx context.Context, stateRoot string) (StagedLaunchCapability, error) {
	if c == nil || !supervisorroot.IsPrivateConfig(stateRoot, c.binding.ConfigPath) {
		return StagedLaunchCapability{}, protocol.ErrConfiguration
	}
	controlContext, cancel, controlErr := c.privateControlContext(ctx)
	if controlErr != nil {
		return StagedLaunchCapability{}, controlErr
	}
	defer cancel()
	if err := c.verify(controlContext); err != nil {
		return StagedLaunchCapability{}, err
	}
	return c.stagedLaunchCapabilityLocked(controlContext)
}

func (c *Client) stagedLaunchCapabilityLocked(ctx context.Context) (StagedLaunchCapability, error) {
	addHelp, err := c.stagedCapabilityProbe(ctx, "add", "--help")
	if err != nil {
		return StagedLaunchCapability{}, err
	}
	capability := StagedLaunchCapability{AddStashed: stagedhelp.Add(addHelp)}
	if !capability.AddStashed {
		return StagedLaunchCapability{}, ErrStagedCapability
	}
	enqueueHelp, err := c.stagedCapabilityProbe(ctx, "enqueue", "--help")
	if err != nil {
		return StagedLaunchCapability{}, err
	}
	capability.EnqueueByID = stagedhelp.Enqueue(enqueueHelp)
	if !capability.EnqueueByID {
		return StagedLaunchCapability{}, ErrStagedCapability
	}
	return capability, nil
}

func (c *Client) stagedCapabilityProbe(ctx context.Context, args ...string) (string, error) {
	result, err := c.command(ctx, nil, args...)
	if pending := transport.PendingFrom(err); pending != nil {
		settled, waitErr := transport.AwaitPending(ctx, pending)
		if transport.PendingFrom(waitErr) != nil {
			return "", errors.Join(ErrStagedCapability, err, waitErr)
		}
		result = settled
		err = waitErr
	}
	if err != nil {
		return "", errors.Join(ErrStagedCapability, err)
	}
	if result.ExitCode != 0 {
		return "", fmt.Errorf("%w: capability probe exited with %d", ErrStagedCapability, result.ExitCode)
	}
	return string(append(append([]byte{}, result.Stdout...), result.Stderr...)), nil
}

// SubmitStagedWithGate performs one managed ordinary staged submission. It
// uses one submission reservation and runs the
// application generation gate and staged commit under one verified
// supervisor-generation lease: the add is issued once, the exact Stashed
// receipt is committed, and only then is that numeric row enqueued. The
// completed add response is the admission receipt; a queue-wide status scan
// would add no authority and would make concurrent submissions contend
// quadratically. A nil gate is described on SubmissionGate.
func (c *Client) SubmitStagedWithGate(ctx context.Context, reservation *taskdir.SubmissionReservation, launch protocol.Launch, gate SubmissionGate, commit SubmissionCommit) (queueobservation.Observation, error) {
	if c == nil {
		return queueobservation.Observation{}, protocol.ErrConfiguration
	}
	unknown := queueobservation.Observation{State: protocol.StateUnknown, Binding: c.binding, Group: "default"}
	if commit == nil {
		return unknown, protocol.ErrConfiguration
	}
	controlContext, cancel, controlErr := c.privateControlContext(ctx)
	if controlErr != nil {
		return unknown, controlErr
	}
	defer cancel()
	var observation queueobservation.Observation
	var submissionErr error
	leaseErr := c.withPrivateSupervisorLease(controlContext, func(lockedContext context.Context) error {
		observation, submissionErr = c.submitStagedLocked(lockedContext, reservation, launch, gate, commit)
		return submissionErr
	})
	if observation.Binding.ConfigPath == "" {
		observation = unknown
	}
	return observation, leaseErr
}

func (c *Client) submitStagedLocked(ctx context.Context, reservation *taskdir.SubmissionReservation, launch protocol.Launch, gate SubmissionGate, commit SubmissionCommit) (queueobservation.Observation, error) {
	unknown := queueobservation.Observation{State: protocol.StateUnknown, Binding: c.binding, Group: "default"}
	if reservation == nil {
		return unknown, task.ErrInvalidPermit
	}
	record, recordErr := reservation.Record()
	if recordErr != nil {
		return unknown, recordErr
	}
	identity := protocol.Identity{RootID: record.RootID, TaskID: record.TaskID, SpecSHA256: record.SpecSHA256, MetaSHA256: record.MetaSHA256}
	unknown.Identity = identity
	if record.Supervisor != c.binding || record.Label != identity.Label() {
		return unknown, protocol.ErrBinding
	}
	launchErr := workerlaunch.Validate(launch, record.RootID)
	if launchErr != nil {
		return unknown, launchErr
	}
	verifyErr := c.verify(ctx)
	if verifyErr != nil {
		unknown.Pending = transport.PendingFrom(verifyErr)
		return unknown, verifyErr
	}
	runnerArguments := workerlaunch.Ordinary(launch, record.TaskID)
	arguments := []string{"add", "--escape", "--stashed", "--label", record.Label, "--print-task-id", "--"}
	var observation queueobservation.Observation
	pending, transitionErr := c.addStagedAfterGate(ctx, gate, append(arguments, runnerArguments...), stagedAddSteps{
		// submit.json is published only in the add's final pre-start
		// callback: a failure before it leaves no marker, so the task can
		// be submitted again.
		consume: reservation.PublishAndConsumeContext,
		receipt: func(_ context.Context, id int64) error {
			identity.NumericTaskID = &id
			var err error
			observation, err = stagedrow.Ordinary(identity, c.binding, id)
			if err != nil {
				return errors.Join(ErrSubmissionUncertain, err)
			}
			return commit(observation)
		},
		enqueue: c.enqueueStagedOrdinaryLocked,
	})
	if transitionErr != nil {
		if !observation.Matched {
			unknown.Pending = pending
			return unknown, transitionErr
		}
		observation.Pending = transport.PendingFrom(transitionErr)
		return observation, transitionErr
	}
	return observation, nil
}

// stagedAddSteps are the domain steps of one staged add. Each runs under the
// queue identity lease: consume as the add's final pre-start callback, receipt
// once the add returned its numeric task ID, and enqueue only after the
// receipt committed.
type stagedAddSteps struct {
	consume func(context.Context) error
	receipt func(context.Context, int64) error
	enqueue func(context.Context, int64) error
}

// addStagedAfterGate owns the ordering every staged add follows: the
// submission gate, then the staged launch capability, then, under the queue
// identity lease, the add whose final pre-start callback consumes the
// create-once authority, the receipt and the enqueue. A failure before the
// lease consumes nothing. The returned pending belongs to a failed
// capability probe or an add whose start is still unsettled.
func (c *Client) addStagedAfterGate(ctx context.Context, gate SubmissionGate, args []string, steps stagedAddSteps) (*Pending, error) {
	authorization, err := c.checkSubmissionGate(ctx, gate)
	if err != nil {
		return nil, err
	}
	if err = c.requireStagedLaunchCapability(ctx, authorization); err != nil {
		return transport.PendingFrom(err), err
	}
	var pending *Pending
	err = c.withPrivateQueueIdentityLease(ctx, func(lockedContext context.Context) error {
		consume := func() error { return steps.consume(lockedContext) }
		id, addPending, addErr := c.stagedAdd(lockedContext, consume, args...)
		pending = addPending
		if addErr != nil {
			return addErr
		}
		if receiptErr := steps.receipt(lockedContext, id); receiptErr != nil {
			return receiptErr
		}
		return steps.enqueue(lockedContext, id)
	})
	return pending, err
}

func (c *Client) stagedAdd(ctx context.Context, consume func() error, args ...string) (int64, *Pending, error) {
	result, err := c.command(ctx, consume, args...)
	pending := transport.PendingFrom(err)
	if pending != nil {
		settled, waitErr := transport.AwaitPending(ctx, pending)
		if transport.PendingFrom(waitErr) != nil {
			return 0, pending, errors.Join(ErrSubmissionUncertain, err, waitErr)
		}
		result = settled
		err = waitErr
	}
	if err != nil {
		if result.Started {
			return 0, nil, errors.Join(ErrSubmissionUncertain, err)
		}
		return 0, nil, err
	}
	id, err := queuestatus.ParseID(strings.TrimSpace(string(result.Stdout)))
	if err != nil {
		return 0, nil, errors.Join(ErrSubmissionUncertain, err)
	}
	return id, nil, nil
}

func (c *Client) enqueueStaged(ctx context.Context, id int64) error {
	if id < 0 {
		return errors.Join(ErrEnqueueUncertain, protocol.ErrUnknown)
	}
	result, err := c.command(ctx, nil, "enqueue", strconv.FormatInt(id, 10))
	if err != nil {
		return errors.Join(ErrEnqueueUncertain, err)
	}
	if result.ExitCode != 0 {
		return fmt.Errorf("%w: enqueue exited with %d", ErrEnqueueUncertain, result.ExitCode)
	}
	return nil
}

// enqueueStagedOrdinaryLocked publishes callback classification before the
// exact Stashed row can run. The caller holds the queue identity lease, so a
// prior inspection classification cannot race numeric-ID reuse.
func (c *Client) enqueueStagedOrdinaryLocked(ctx context.Context, id int64) error {
	if err := c.RegisterPrivateOrdinaryTerminalEvent(ctx, id); err != nil {
		return err
	}
	return c.enqueueStaged(ctx, id)
}

// RecoverStagedWithGate revalidates an exact ordinary identity and numeric row
// as StateStashed before rerunning the application commit and enqueueing only
// that numeric ID. Application-owned generation and staged-capability
// authorization are evaluated under the same supervisor lease. Already
// scheduled rows remain unknown to this API; only the application can accept
// them from an independently durable receipt. A nil gate is described on
// SubmissionGate.
func (c *Client) RecoverStagedWithGate(ctx context.Context, identity protocol.Identity, numericTaskID int64, gate SubmissionGate, commit SubmissionCommit) (queueobservation.Observation, error) {
	if c == nil {
		return queueobservation.Observation{Identity: identity}, protocol.ErrConfiguration
	}
	identity, err := stagedrow.IdentityWithID(identity, numericTaskID)
	if err != nil {
		return queueobservation.Observation{Identity: identity}, err
	}
	staged, err := stagedrow.Ordinary(identity, c.binding, numericTaskID)
	if err != nil {
		return staged, err
	}
	return c.commitStagedObservation(ctx, staged, gate, commit)
}

func (c *Client) commitStagedObservation(ctx context.Context, staged queueobservation.Observation, gate SubmissionGate, commit SubmissionCommit) (queueobservation.Observation, error) {
	if c == nil {
		return staged, protocol.ErrConfiguration
	}
	if commit == nil {
		return staged, protocol.ErrConfiguration
	}
	validationErr := stagedrow.ValidateOrdinary(staged, c.binding)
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
		result, commitErr = c.commitStagedObservationLocked(lockedContext, staged, gate, commit)
		return commitErr
	})
	return result, leaseErr
}

func (c *Client) commitStagedObservationLocked(ctx context.Context, staged queueobservation.Observation, gate SubmissionGate, commit SubmissionCommit) (queueobservation.Observation, error) {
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
	return c.commitStagedObservationWithQueueIdentityMutation(ctx, staged, commit)
}

func (c *Client) commitStagedObservationWithQueueIdentityMutation(ctx context.Context, staged queueobservation.Observation, commit SubmissionCommit) (queueobservation.Observation, error) {
	result := staged
	leaseErr := c.withPrivateQueueIdentityMutation(ctx, func(identityContext context.Context) error {
		current, reconcileErr := c.reconcileStagedOrdinaryLocked(identityContext, staged.Identity)
		result = current
		if reconcileErr != nil {
			return reconcileErr
		}
		if current.State != protocol.StateStashed {
			return protocol.ErrUnknown
		}
		if commitErr := commit(current); commitErr != nil {
			return commitErr
		}
		if enqueueErr := c.enqueueStagedOrdinaryLocked(identityContext, current.NumericTaskID); enqueueErr != nil {
			result.Pending = transport.PendingFrom(enqueueErr)
			return enqueueErr
		}
		return nil
	})
	return result, leaseErr
}

func (c *Client) reconcileStagedOrdinaryLocked(ctx context.Context, identity protocol.Identity) (queueobservation.Observation, error) {
	identity = queueobservation.Snapshot(identity)
	unknown := queueobservation.Observation{State: protocol.StateUnknown, Group: "default", Identity: identity, Binding: c.binding}
	if err := queueobservation.Validate(identity); err != nil {
		return unknown, err
	}
	if identity.NumericTaskID == nil {
		return unknown, protocol.ErrUnknown
	}
	snapshot, err := c.snapshotAfterVerify(ctx, "label="+identity.Label())
	if err != nil {
		unknown.Pending = transport.PendingFrom(err)
		return unknown, err
	}
	observation, err := queueobservation.Match(snapshot.Jobs, identity, c.binding)
	if err != nil {
		return observation, err
	}
	if (observation.State != protocol.StateStashed && observation.State != protocol.StateQueued) || observation.Group != "default" {
		return observation, protocol.ErrUnknown
	}
	return observation, nil
}
