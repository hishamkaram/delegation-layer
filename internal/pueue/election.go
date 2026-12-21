package pueue

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/controlenv"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"golang.org/x/sys/unix"
)

const (
	// Queue maintenance can wait for the current generation lease, observe the
	// complete queue, let terminal rows settle, and remove the exact authorized
	// rows. Give each phase one observation window while keeping the window
	// independent from a longer admission timeout.
	privateQueueMaintenanceObservationPhases = 3
	privateQueueSettlementPoll               = 25 * time.Millisecond
)

type privateQueueMaintenanceRun struct {
	worker      *Client
	stateRoot   string
	private     bool
	scheduled   bool
	lockMode    int
	passTimeout time.Duration
}

// MaintainPrivateQueue opportunistically reaps terminal private-supervisor
// rows that the application has authorized from durable evidence. It returns
// true when this private client can perform or coalesce that cleanup. It never
// waits behind an active lifecycle transition and it never changes admission
// or inspection authority when maintenance cannot run.
func (c *Client) MaintainPrivateQueue(ctx context.Context) bool {
	if ctx == nil || c == nil || !isPrivateClient(c) || c.options.SuccessfulCleanupAuthorizer == nil {
		return false
	}
	finish, _, available := c.beginPrivateMaintenance()
	if finish == nil {
		return available
	}
	c.runPrivateQueueMaintenance(ctx, finish, false)
	return true
}

func newPrivateQueueMaintenanceRun(client *Client, scheduled bool) privateQueueMaintenanceRun {
	lockMode := unix.LOCK_SH | unix.LOCK_NB
	if scheduled {
		lockMode = unix.LOCK_SH
	}
	worker := client.backgroundClient()
	stateRoot, private := supervisorroot.ForConfig(worker.binding.ConfigPath)
	return privateQueueMaintenanceRun{
		worker:      worker,
		stateRoot:   stateRoot,
		private:     private,
		scheduled:   scheduled,
		lockMode:    lockMode,
		passTimeout: privateQueueMaintenanceTimeout(client.options.ObservationTimeout),
	}
}

func (c *Client) runPrivateQueueMaintenance(ctx context.Context, finish func(), waitForLease bool) {
	finishOnReturn := true
	defer func() {
		if finishOnReturn {
			finish()
		}
	}()
	ownerContext := ctx
	if waitForLease {
		// A scheduled owner has already left the admission critical path. Its
		// journal generation and election define lifetime; caller cancellation
		// cannot revoke work that was durably requested.
		ownerContext = context.WithoutCancel(ctx)
	}
	run := newPrivateQueueMaintenanceRun(c, waitForLease)
	for {
		skipped, err := run.attempt(ownerContext)
		if skipped {
			return
		}
		if waitForLease {
			resume, waitErr := waitPrivateQueueMaintenancePending(ownerContext, run.stateRoot, run.private, err)
			if waitErr != nil {
				c.ReportDiagnostic(fmt.Errorf("delegate: terminal supervisor cleanup deferred: %w", errors.Join(err, waitErr)))
				return
			}
			if resume {
				// Pending completion is visible before a retained election lock is
				// necessarily released. Re-enter only after observing that release,
				// otherwise this owner can mistake itself for a contender and leave
				// its durable wake unattempted.
				continue
			}
		}
		if err != nil {
			finishOnReturn = !retainPrivateQueueWorkUntilPending(err, finish)
			c.ReportDiagnostic(fmt.Errorf("delegate: terminal supervisor cleanup deferred: %w", err))
		}
		return
	}
}

func (run privateQueueMaintenanceRun) attempt(ctx context.Context) (bool, error) {
	if run.scheduled {
		if run.private {
			owned, err := runElectedPrivateQueueMaintenance(ctx, run.stateRoot, func() error { return run.maintain(ctx) })
			return err == nil && !owned, err
		}
		return false, run.maintain(ctx)
	}
	if !run.private {
		return false, run.maintain(ctx)
	}
	acquired, err := tryWithPrivateQueueMaintenance(ctx, run.stateRoot, func() error { return run.maintain(ctx) })
	return err == nil && !acquired, err
}

func (run privateQueueMaintenanceRun) maintain(ctx context.Context) error {
	maintenanceContext, cancel := run.maintenanceContext(ctx)
	defer cancel()
	for {
		pending, err := run.maintainGeneration(maintenanceContext)
		if err != nil || !pending {
			return err
		}
		// Requests published after this pass's target need a fresh queue
		// observation. Give the completion wave one more bounded quiet window so
		// the next pass captures the latest generation instead of scanning once
		// per callback in a burst. The window holds no generation lease, so a
		// waiting lifecycle transition can enter between generations.
		if err = settlePrivateQueueMaintenanceWake(maintenanceContext, run.stateRoot); err != nil {
			return err
		}
	}
}

func (run privateQueueMaintenanceRun) maintenanceContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if run.scheduled {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, run.passTimeout)
}

func (run privateQueueMaintenanceRun) acquireGenerationLock(ctx context.Context, root string, callback func(context.Context) error) error {
	return withPublishedPrivateLockContext(ctx, root, "bootstrap.lock", run.lockMode, callback)
}

// withGeneration runs one protected phase of a pass under the shared
// generation lease and revalidates the canonical generation inside it. A pass
// releases the lease between phases, so each phase repeats this check. entered
// is false only when a non-blocking pass found a lifecycle transition active.
func (run privateQueueMaintenanceRun) withGeneration(ctx context.Context, phase func(context.Context) error) (entered bool, resultErr error) {
	resultErr = run.worker.withPrivateSupervisorLock(ctx, func(lockedContext context.Context) error {
		entered = true
		current, found, err := generationhistory.ResolveWithLock(lockedContext, run.stateRoot, run.worker.binding)
		if err != nil {
			return err
		}
		if !found {
			return protocol.ErrPrivateSupervisorMigrationRequired
		}
		complete, err := generationhistory.Complete(run.stateRoot, current)
		if err != nil {
			return err
		}
		if !complete {
			return protocol.ErrPrivateSupervisorMigrationRequired
		}
		if !supervisorref.SameSupervisorIdentity(run.worker.runtimeBinding, current) {
			return errors.Join(protocol.ErrBinding, protocol.ErrPrivateSupervisorMigrationRequired)
		}
		// Only this exclusively owned worker adopts the published generation.
		// The caller's binding retains its saved provenance; runtime installation
		// metadata never replaces the generation journal's authority.
		run.worker.binding = current
		return phase(lockedContext)
	}, run.acquireGenerationLock)
	return entered, resultErr
}

// withBegunGeneration is withGeneration for a later phase of a begun pass.
// That pass must settle, so a skipped non-blocking acquisition is a fault
// rather than a silent success.
func (run privateQueueMaintenanceRun) withBegunGeneration(ctx context.Context, phase func(context.Context) error) error {
	entered, err := run.withGeneration(ctx, phase)
	if err == nil && !entered {
		return errSupervisorLockBusy
	}
	return err
}

// maintainGeneration begins a pass under one generation lease. A refused,
// skipped, or unneeded generation stays unattempted; a begun pass settles
// unless a command is still pending.
func (run privateQueueMaintenanceRun) maintainGeneration(ctx context.Context) (bool, error) {
	var target uint64
	var full, begun bool
	_, beginErr := run.withGeneration(ctx, func(lockedContext context.Context) error {
		var err error
		target, full, begun, err = beginPrivateQueueMaintenancePass(lockedContext, run.stateRoot, !run.scheduled)
		return err
	})
	if beginErr != nil || !begun {
		return false, beginErr
	}
	cleanErr := run.cleanBegunGeneration(ctx, full)
	if len(transport.PendingHandles(cleanErr)) != 0 {
		// An observer deadline does not settle the pass: the command still owns
		// its result and may still mutate the queue. Keep this generation
		// unattempted so the scheduled owner resumes it after natural completion.
		return false, cleanErr
	}
	pending, stateErr := finishPrivateQueueMaintenancePass(ctx, run.stateRoot, target, full, cleanErr == nil)
	if stateErr != nil {
		return false, errors.Join(cleanErr, stateErr)
	}
	if cleanErr != nil {
		return false, cleanErr
	}
	return pending, nil
}

// cleanBegunGeneration runs the phases of one begun pass and joins their
// faults. A full-recovery generation first releases custody that needs no
// queue observation, with neither lease held and before the endpoint is
// verified, so a stopped supervisor cannot strand closed custody. The queue
// capture then prepares evidence under the protected phase; a failed capture
// hands no candidate to custody and publishes no evidence.
func (run privateQueueMaintenanceRun) cleanBegunGeneration(ctx context.Context, full bool) error {
	var custodyErr error
	if full {
		custodyErr = run.worker.releasePrivateTerminalCustody(ctx, &privateCleanupCapture{}, true)
	}
	var capture privateCleanupCapture
	err := run.withBegunGeneration(ctx, func(lockedContext context.Context) error {
		var captureErr error
		capture, captureErr = run.worker.capturePrivateCleanup(lockedContext, !full)
		return captureErr
	})
	if err != nil {
		return errors.Join(custodyErr, err, capture.pass.Faults())
	}
	return errors.Join(custodyErr, run.cleanCapturedGeneration(ctx, capture, !full))
}

// cleanCapturedGeneration finishes the queue work of a begun pass. Custody of
// the captured candidates runs with neither the generation lease nor queue
// identity; removal then reacquires both and revalidates the capture, so a
// custody fault never withholds a row that the application still authorizes.
// A settling plan recaptures the same generation after a quiet poll that also
// holds neither lease.
func (run privateQueueMaintenanceRun) cleanCapturedGeneration(ctx context.Context, capture privateCleanupCapture, eventOnly bool) error {
	for {
		custodyErr := run.worker.releasePrivateTerminalCustody(ctx, &capture, false)
		settling := false
		err := run.withBegunGeneration(ctx, func(lockedContext context.Context) error {
			var removeErr error
			settling, removeErr = run.worker.removeCapturedPrivateCleanup(lockedContext, &capture)
			return removeErr
		})
		if err = errors.Join(custodyErr, err); err != nil || !settling {
			return errors.Join(err, capture.pass.Faults())
		}
		if err = waitPrivateQueueSettlement(ctx); err != nil {
			return errors.Join(err, capture.pass.Faults())
		}
		prior := capture
		err = run.withBegunGeneration(ctx, func(lockedContext context.Context) error {
			var captureErr error
			capture, captureErr = run.worker.capturePrivateCleanupAfter(lockedContext, eventOnly, prior)
			return captureErr
		})
		if err != nil {
			// The recapture's faults already include prior's.
			return errors.Join(err, capture.pass.Faults())
		}
	}
}

func waitPrivateQueueMaintenancePending(ctx context.Context, stateRoot string, private bool, err error) (bool, error) {
	pending := transport.PendingHandles(err)
	if len(pending) == 0 {
		return false, nil
	}
	for _, handle := range pending {
		select {
		case <-handle.Done():
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
	if private {
		if waitErr := WaitForPrivateQueueMaintenanceIdle(ctx, stateRoot); waitErr != nil {
			return false, waitErr
		}
	}
	return true, nil
}

func retainPrivateQueueWorkUntilPending(err error, finish func()) bool {
	pending := transport.PendingHandles(err)
	if len(pending) == 0 {
		return false
	}
	// The work token was admitted before Close could begin. Transfer it to the
	// sole pending-command waiter so client-owned resources outlive every
	// control process started by this background operation.
	go func() {
		for _, handle := range pending {
			<-handle.Done()
		}
		finish()
	}()
	return true
}

func privateQueueMaintenanceTimeout(observationTimeout time.Duration) time.Duration {
	if observationTimeout <= 0 || observationTimeout > DefaultObservationTimeout {
		observationTimeout = DefaultObservationTimeout
	}
	return observationTimeout * privateQueueMaintenanceObservationPhases
}

// SchedulePrivateQueueMaintenance admits one bounded maintenance attempt under
// the client's lifecycle owner. Close waits for admitted work, so maintenance
// cannot outlive the state and configuration resources used by the client.
func (c *Client) SchedulePrivateQueueMaintenance(ctx context.Context) bool {
	if ctx == nil || c == nil || !isPrivateClient(c) || c.options.SuccessfulCleanupAuthorizer == nil {
		return false
	}
	stateRoot, _ := supervisorroot.ForConfig(c.binding.ConfigPath)
	if _, err := requestPrivateQueueMaintenance(ctx, stateRoot); err != nil {
		c.ReportDiagnostic(fmt.Errorf("delegate: terminal supervisor cleanup request deferred: %w", err))
		return false
	}
	return c.ScheduleRequestedPrivateQueueMaintenance(ctx)
}

// ScheduleRequestedPrivateQueueMaintenance starts a best-effort owner for a
// request already persisted by the terminal callback. It never consumes or
// duplicates that request when binding the active supervisor fails.
func (c *Client) ScheduleRequestedPrivateQueueMaintenance(ctx context.Context) bool {
	if ctx == nil || c == nil || !isPrivateClient(c) || c.options.SuccessfulCleanupAuthorizer == nil {
		return false
	}
	if c.options.PrivateMaintenanceLauncher != nil {
		stateRoot, _ := supervisorroot.ForConfig(c.binding.ConfigPath)
		// The wake is already durable. Launch has its own bounded lifetime so an
		// inspection poll deadline cannot revoke the maintenance handoff after
		// publication succeeded.
		launchContext, cancelLaunch := context.WithTimeout(context.WithoutCancel(ctx), DefaultObservationTimeout)
		environment := c.options.PrivateMaintenanceEnvironment
		if environment == nil {
			environment = controlenv.Default()
		}
		err := c.options.PrivateMaintenanceLauncher(launchContext, c.options.ControlOwnerExecutable, stateRoot, append([]string{}, environment...))
		cancelLaunch()
		if err != nil {
			c.ReportDiagnostic(fmt.Errorf("delegate: terminal supervisor cleanup owner deferred: %w", err))
			return false
		}
		return true
	}
	finish, err := c.beginCommandWork()
	if err != nil {
		return false
	}
	maintenanceContext := context.WithoutCancel(ctx)
	go c.runPrivateQueueMaintenance(maintenanceContext, finish, true)
	return true
}

// RunRequestedPrivateQueueMaintenance owns already-persisted maintenance in
// the current process. delegate-run uses it after becoming the independent
// process owner; focused package tests use it through the scheduler above.
func (c *Client) RunRequestedPrivateQueueMaintenance(ctx context.Context) bool {
	if ctx == nil || c == nil || !isPrivateClient(c) || c.options.SuccessfulCleanupAuthorizer == nil {
		return false
	}
	finish, err := c.beginCommandWork()
	if err != nil {
		return false
	}
	c.runPrivateQueueMaintenance(context.WithoutCancel(ctx), finish, true)
	return true
}
