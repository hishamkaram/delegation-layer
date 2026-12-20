package pueue

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/cleanup"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueidentity"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
)

// PrivateQueueCleanupPlan separates removal authority from a bounded retry
// hint. RemoveIDs are exact terminal rows authorized by application evidence.
// Settling is true only when that evidence is already terminal while its queue
// row has not yet advanced; it never authorizes a removal by itself.
type PrivateQueueCleanupPlan struct {
	RemoveIDs []int64
	Settling  bool
}

// PrivateTerminalCustodyScope is the work one maintenance phase hands to the
// custody owner. Candidates is a copy of the snapshot rows selected by one
// capture: a full capture can include active, unrelated, and duplicate-label
// witnesses, and preparation may have skipped or deferred any row. A candidate
// carries no terminal, closure, or release authority; the consumer validates
// its canonical records before releasing anything. Full marks the separate
// full-recovery phase: it runs once per full-recovery generation with no
// candidates, before the supervisor endpoint is verified or the queue
// captured, so custody that needs no queue row is reconciled even when the
// queue is unavailable. Capture phases, including settling recaptures, are
// never Full.
type PrivateTerminalCustodyScope struct {
	Candidates []queuestatus.Job
	Full       bool
}

// cleanSuccessfulTasks removes only exact terminal rows authorized by the
// application. It never issues broad clean, including after status overflow.
func (c *Client) cleanSuccessfulTasks(ctx context.Context) error {
	for {
		settling, err := c.cleanSuccessfulTasksPass(ctx)
		if err != nil {
			return err
		}
		if !settling {
			return nil
		}
		// A settling hint grants no removal authority. Release queue identity
		// while the daemon advances its row, then reacquire it for a fresh
		// snapshot and application decision. This keeps admission available
		// without weakening the snapshot-to-removal identity invariant.
		if err = waitPrivateQueueSettlement(ctx); err != nil {
			return err
		}
	}
}

// privateCleanupCapture is one identity-protected cleanup observation: the
// queue snapshot that removal must later revalidate and the terminal
// candidates whose evidence was prepared from that same snapshot.
type privateCleanupCapture struct {
	snapshot queuestatus.QueueSnapshot
	pass     cleanup.Candidates
}

func (c *Client) cleanSuccessfulTasksPass(ctx context.Context) (bool, error) {
	capture, err := c.capturePrivateCleanup(ctx, false)
	if err != nil {
		return false, errors.Join(err, capture.pass.Faults())
	}
	settling, err := c.removeCapturedPrivateCleanup(ctx, &capture)
	return settling, errors.Join(err, capture.pass.Faults())
}

// removeCapturedPrivateCleanup asks the application to authorize one capture
// and removes only the exact rows that a fresh identity-protected snapshot
// still shows unchanged. It reports whether the plan asked to settle. A
// candidate the authorizer could not prove is recorded in the capture and
// never removed.
func (c *Client) removeCapturedPrivateCleanup(ctx context.Context, capture *privateCleanupCapture) (bool, error) {
	plan, err := c.authorizePrivateCleanupCapture(ctx, *capture)
	if err != nil && !capture.pass.RecordFaults(err) {
		return false, err
	}
	plan.RemoveIDs = capture.pass.RemovableIDs(plan.RemoveIDs)
	if len(plan.RemoveIDs) != 0 {
		err = c.withPrivateQueueIdentityMutation(ctx, func(lockedContext context.Context) error {
			current, snapshotErr := c.privateCleanupSnapshot(lockedContext)
			if snapshotErr != nil {
				return snapshotErr
			}
			if validateAuthorizedTerminalRows(capture.snapshot, current, plan.RemoveIDs) != nil {
				return ErrCleanupAuthorization
			}
			return c.removeAuthorizedTerminalRows(lockedContext, current, plan.RemoveIDs)
		})
		if err != nil {
			return false, err
		}
	}
	if err = c.clearStalePrivateTerminalEvents(ctx); err != nil {
		return false, err
	}
	return plan.Settling, nil
}

// clearStalePrivateTerminalEvents repairs a callback candidate left behind
// after its queue row was removed. The fresh full snapshot and the event
// retirement must share the queue-identity mutation lease so a new submission
// cannot reuse an ID between those operations.
func (c *Client) clearStalePrivateTerminalEvents(ctx context.Context) error {
	if c == nil {
		return protocol.ErrConfiguration
	}
	stateRoot, private := supervisorroot.ForConfig(c.binding.ConfigPath)
	if !private {
		return nil
	}
	enabled, err := c.PrivateTerminalEventsEnabled(ctx)
	if err != nil || !enabled {
		return err
	}
	pending, err := privateTerminalEventWakePending(ctx, stateRoot)
	if err != nil || !pending {
		return err
	}
	return c.withPrivateQueueIdentityMutation(ctx, func(lockedContext context.Context) error {
		snapshot, snapshotErr := c.privateCleanupSnapshot(lockedContext)
		if snapshotErr != nil {
			return snapshotErr
		}
		return c.clearPrivateTerminalEventsForAbsentRows(lockedContext, snapshot)
	})
}

func validateAuthorizedTerminalRows(authorized, current queuestatus.QueueSnapshot, ids []int64) error {
	if !queueidentity.SameTerminalRows(authorized, current, ids) {
		return ErrCleanupAuthorization
	}
	return nil
}

// capturePrivateCleanup takes one queue snapshot and prepares the evidence of
// its terminal candidates while queue identity protects that snapshot, so
// worker observations are published only from rows that are still current.
func (c *Client) capturePrivateCleanup(ctx context.Context, eventOnly bool) (privateCleanupCapture, error) {
	return c.capturePrivateCleanupAfter(ctx, eventOnly, privateCleanupCapture{})
}

// capturePrivateCleanupAfter captures again within the pass of prior: its
// failed candidates are neither prepared nor handed on, and its faults are
// carried until the pass ends. A failed capture returns only those faults,
// already including prior's, beside its error.
func (c *Client) capturePrivateCleanupAfter(ctx context.Context, eventOnly bool, prior privateCleanupCapture) (privateCleanupCapture, error) {
	if c == nil {
		return privateCleanupCapture{}, protocol.ErrConfiguration
	}
	stateRoot, private := supervisorroot.ForConfig(c.binding.ConfigPath)
	if !private {
		return privateCleanupCapture{}, protocol.ErrConfiguration
	}
	if c.options.SuccessfulCleanupAuthorizer == nil {
		return privateCleanupCapture{}, ErrCleanupAuthorization
	}
	capture := privateCleanupCapture{pass: prior.pass.Recapture()}
	err := c.withPrivateQueueIdentityMutation(ctx, func(lockedContext context.Context) error {
		var readErr error
		capture.snapshot, readErr = c.privateCleanupSnapshot(lockedContext)
		if readErr != nil {
			return readErr
		}
		jobs, readErr := c.privateTerminalEventJobs(lockedContext, stateRoot, queuestatus.CloneQueueSnapshot(capture.snapshot).Jobs, eventOnly)
		capture.pass.Select(jobs)
		if readErr != nil || c.options.PrivateTerminalEvidencePreparer == nil {
			return readErr
		}
		prepareErr := c.options.PrivateTerminalEvidencePreparer(lockedContext, stateRoot, c.binding, capture.pass.Jobs())
		if prepareErr != nil && capture.pass.RecordFaults(prepareErr) {
			return nil
		}
		return prepareErr
	})
	if err != nil {
		// A failed capture hands nothing on, but it keeps the pass's
		// candidate faults, including any it recorded before failing.
		return privateCleanupCapture{pass: capture.pass.Recapture()}, err
	}
	return capture, nil
}

// authorizePrivateCleanupCapture asks the application-owned policy to validate
// the captured terminal rows. Authorization is read-only and runs outside the
// queue identity mutation lease.
func (c *Client) authorizePrivateCleanupCapture(ctx context.Context, capture privateCleanupCapture) (PrivateQueueCleanupPlan, error) {
	if c == nil {
		return PrivateQueueCleanupPlan{}, protocol.ErrConfiguration
	}
	stateRoot, private := supervisorroot.ForConfig(c.binding.ConfigPath)
	if !private {
		return PrivateQueueCleanupPlan{}, protocol.ErrConfiguration
	}
	if c.options.SuccessfulCleanupAuthorizer == nil {
		return PrivateQueueCleanupPlan{}, ErrCleanupAuthorization
	}
	return c.options.SuccessfulCleanupAuthorizer(ctx, stateRoot, c.binding, capture.pass.Jobs())
}

// releasePrivateTerminalCustody hands one capture to the application custody
// owner. Its caller holds neither the generation lease nor queue identity. A
// candidate whose evidence the owner could not prove is recorded in the
// capture, so no later step of the pass acts on it; any other fault is
// returned.
func (c *Client) releasePrivateTerminalCustody(ctx context.Context, capture *privateCleanupCapture, full bool) error {
	if c == nil {
		return protocol.ErrConfiguration
	}
	if c.options.PrivateTerminalCustodyReleaser == nil || (!full && len(capture.pass.Jobs()) == 0) {
		return nil
	}
	stateRoot, private := supervisorroot.ForConfig(c.binding.ConfigPath)
	if !private {
		return protocol.ErrConfiguration
	}
	// The consumer gets its own deep copy, so it cannot rewrite the capture
	// that authorization and removal revalidation consume afterwards.
	candidates := queuestatus.CloneQueueSnapshot(queuestatus.QueueSnapshot{Jobs: capture.pass.Jobs()}).Jobs
	scope := PrivateTerminalCustodyScope{Candidates: candidates, Full: full}
	err := capture.pass.WithholdFaults(c.options.PrivateTerminalCustodyReleaser(ctx, stateRoot, c.binding, scope))
	if err != nil {
		return fmt.Errorf("private terminal custody release: %w", err)
	}
	return nil
}

func (c *Client) privateCleanupSnapshot(ctx context.Context) (queuestatus.QueueSnapshot, error) {
	if err := c.verify(ctx); err != nil {
		return queuestatus.QueueSnapshot{}, err
	}
	return c.snapshotAfterVerifySettled(ctx)
}

func waitPrivateQueueSettlement(ctx context.Context) error {
	timer := time.NewTimer(privateQueueSettlementPoll)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (c *Client) removeAuthorizedTerminalRows(ctx context.Context, snapshot queuestatus.QueueSnapshot, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	args, valid := queueidentity.RemovalArgs(snapshot, ids)
	if !valid {
		return ErrCleanupAuthorization
	}
	// Pueue accepts multiple explicit IDs in one remove command. Every ID still
	// names the authorized row here because it remains present from the snapshot
	// through this command; a concurrent add therefore cannot reuse it.
	result, err := c.command(ctx, nil, args...)
	if pending := transport.PendingFrom(err); pending != nil {
		settled, waitErr := transport.AwaitPending(ctx, pending)
		result, err = settled, waitErr
	}
	if err = errors.Join(err, result.Err); err != nil {
		return err
	}
	// Durable evidence authorized every row, including rows recovered without
	// an event. Retire callback state after successful removal; failed removals
	// keep it so the next maintenance generation can retry the exact row. A new
	// submission also replaces classification before enqueue, covering a crash
	// between successful removal and this bounded cleanup.
	return c.ClearPrivateTerminalEvents(ctx, ids...)
}
