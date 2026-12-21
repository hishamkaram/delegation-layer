package guardian

import (
	"context"
	"errors"
	"fmt"
	"time"

	guardiancontainment "github.com/hishamkaram/delegation-layer/internal/guardian/containment"
	guardianreader "github.com/hishamkaram/delegation-layer/internal/guardian/internal/reader"
	guardianwire "github.com/hishamkaram/delegation-layer/internal/guardian/internal/wire"
	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/lifetime/launchset"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	silencepolicy "github.com/hishamkaram/delegation-layer/internal/task/silence"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
)

type lifetimeGuardianServeResult struct {
	err             error
	continueServing bool
}

func (g *Guardian) serve(ctx context.Context, reader *guardianreader.Reader, waitDone <-chan error) lifetimeGuardianServeResult {
	deadlineTimer, deadlineEvents := lifetimeGuardianDeadlineTimer(g.options.Deadline)
	if deadlineTimer != nil {
		defer deadlineTimer.Stop()
	}
	startupTimer, startupEvents := g.startupTimer()
	if startupTimer != nil {
		defer startupTimer.Stop()
	}
	stopTimer, stopEvents := lifetimeGuardianStopTimer(g.options.UserStop, g.options.StopPoll)
	if stopTimer != nil {
		defer stopTimer.Stop()
	}
	for {
		if g.helloReceived {
			startupEvents = nil
			if startupTimer != nil {
				startupTimer.Stop()
			}
		}
		if result, handled := g.tryServeReadEvent(ctx, reader); handled {
			if result.continueServing {
				continue
			}
			return result
		}
		if g.deadlineReached() {
			return g.recoverForCause(ctx, errLifetimeGuardianDeadline, lifetimerecord.LifetimeTerminationBudget)
		}
		result := g.waitForServeEvent(ctx, reader, waitDone, deadlineEvents, stopEvents, startupEvents)
		if result.continueServing {
			continue
		}
		return result
	}
}

func (g *Guardian) tryServeReadEvent(ctx context.Context, reader *guardianreader.Reader) (lifetimeGuardianServeResult, bool) {
	select {
	case event, ok := <-reader.Events():
		return g.handleReadEvent(ctx, event, ok), true
	default:
		return lifetimeGuardianServeResult{}, false
	}
}

func (g *Guardian) waitForServeEvent(
	ctx context.Context,
	reader *guardianreader.Reader,
	waitDone <-chan error,
	deadlineEvents <-chan time.Time,
	stopEvents <-chan time.Time,
	startupEvents <-chan time.Time,
) lifetimeGuardianServeResult {
	select {
	case event, ok := <-reader.Events():
		return g.handleReadEvent(ctx, event, ok)
	case waitErr := <-waitDone:
		return g.handleWorkerExit(ctx, waitErr)
	case <-deadlineEvents:
		return g.recoverForCause(ctx, errLifetimeGuardianDeadline, lifetimerecord.LifetimeTerminationBudget)
	case <-stopEvents:
		return g.handleUserStop(ctx)
	case <-startupEvents:
		return g.recoverForCause(ctx, errLifetimeGuardianStartupDeadline, lifetimerecord.LifetimeTerminationRecovery)
	case <-ctx.Done():
		cause := fmt.Errorf("lifetime guardian context ended: %w", ctx.Err())
		return g.recoverForCause(ctx, cause, lifetimerecord.LifetimeTerminationRecovery)
	}
}

func (g *Guardian) handleWorkerExit(ctx context.Context, waitErr error) lifetimeGuardianServeResult {
	g.workerWaitObserved = true
	g.workerWaitErr = waitErr
	cause := errLifetimeGuardianWorkerLost
	if waitErr != nil {
		cause = errors.Join(cause, waitErr)
	}
	return g.recoverForCause(ctx, cause, lifetimerecord.LifetimeTerminationRecovery)
}

func (g *Guardian) handleUserStop(ctx context.Context) lifetimeGuardianServeResult {
	requested, err := g.options.UserStop()
	if errors.Is(err, prooferr.ErrUncertainDurability) {
		// A visible request that could not be proven durable grants no
		// termination: a crash could still remove it. The work keeps its
		// deadline and worker supervision, and the next poll repeats the proof.
		return lifetimeGuardianServeResult{continueServing: true}
	}
	if err != nil {
		return g.recoverForCause(ctx, fmt.Errorf("read durable user stop request: %w", err), lifetimerecord.LifetimeTerminationRecovery)
	}
	if !requested {
		return lifetimeGuardianServeResult{continueServing: true}
	}
	return g.recoverForCause(ctx, errLifetimeGuardianStopRequested, lifetimerecord.LifetimeTerminationRequested)
}

func lifetimeGuardianStopTimer(check func() (bool, error), interval time.Duration) (*time.Ticker, <-chan time.Time) {
	if check == nil {
		return nil, nil
	}
	ticker := time.NewTicker(interval)
	return ticker, ticker.C
}

func (g *Guardian) handleReadEvent(ctx context.Context, event guardianreader.Event, ok bool) lifetimeGuardianServeResult {
	if !ok {
		return g.recoverForCause(ctx, errLifetimeGuardianWorkerLost, lifetimerecord.LifetimeTerminationRecovery)
	}
	if event.Err != nil {
		if g.deadlineReached() {
			return g.recoverForCause(ctx, errLifetimeGuardianDeadline, lifetimerecord.LifetimeTerminationBudget)
		}
		if ctx.Err() != nil {
			return g.recoverForCause(ctx, fmt.Errorf("lifetime guardian context ended: %w", ctx.Err()), lifetimerecord.LifetimeTerminationRecovery)
		}
		cause := fmt.Errorf("%w: control channel: %w", errLifetimeGuardianWorkerLost, event.Err)
		return g.recoverForCause(ctx, cause, lifetimerecord.LifetimeTerminationRecovery)
	}
	terminal, err := g.handleMessage(ctx, event.Message)
	if err == nil {
		return lifetimeGuardianServeResult{continueServing: !terminal}
	}
	if terminal {
		return lifetimeGuardianServeResult{err: err}
	}
	recovery := g.recoverWithCause(ctx, err)
	return lifetimeGuardianServeResult{err: recovery}
}

func (g *Guardian) handleMessage(ctx context.Context, message guardianwire.Message) (bool, error) {
	switch message.Type {
	case guardianwire.Hello:
		return false, g.handleHello(ctx, message)
	case guardianwire.Begin:
		return g.handleBegin(ctx, message)
	case guardianwire.Started:
		return false, g.handleStarted(ctx, message)
	case guardianwire.Failed:
		return false, g.handleFailed(ctx, message)
	case guardianwire.Finish:
		return false, g.handleFinish(ctx, message)
	case guardianwire.Stop:
		cause := lifetimerecord.LifetimeTerminationBudget
		if message.Cause == silencepolicy.StopCauseOutputSilence {
			cause = message.Cause
		}
		return g.handleTermination(ctx, message, cause)
	case guardianwire.Close:
		return g.handleTermination(ctx, message, lifetimerecord.LifetimeTerminationCompleted)
	default:
		return false, g.reject(ctx, message, guardianwire.CodeInvalidOrder)
	}
}

func (g *Guardian) handleHello(ctx context.Context, message guardianwire.Message) error {
	if g.helloReceived {
		return g.reject(ctx, message, guardianwire.CodeInvalidOrder)
	}
	if g.startupExpired() {
		return errLifetimeGuardianStartupDeadline
	}
	g.helloReceived = true
	return g.reply(ctx, message, true, "")
}

func (g *Guardian) handleBegin(ctx context.Context, message guardianwire.Message) (bool, error) {
	if err := g.requireReady(message, true); err != nil {
		return false, g.reject(ctx, message, guardianwire.CodeInvalidOrder)
	}
	if g.deadlineReached() {
		cleanupCtx, cancel := g.cleanupContext(ctx)
		terminationErr := g.terminateAndRecord(cleanupCtx, lifetimerecord.LifetimeTerminationBudget)
		cancel()
		if terminationErr == nil {
			g.terminal = true
			return true, g.reject(ctx, message, guardianwire.CodeDeadline)
		}
		replyErr := g.reject(ctx, message, guardianwire.CodeTermination)
		return false, errors.Join(terminationErr, replyErr)
	}
	if message.Sequence > launchset.MaxLifetimeLaunches || message.Sequence != g.nextSequence+1 {
		return false, g.reject(ctx, message, guardianwire.CodeInvalidOrder)
	}
	g.nextSequence = message.Sequence
	g.authorizedSequence = message.Sequence
	return false, g.reply(ctx, message, true, "")
}

func (g *Guardian) handleStarted(ctx context.Context, message guardianwire.Message) error {
	if err := g.requireReady(message, false); err != nil || g.authorizedSequence != message.Sequence {
		return g.reject(ctx, message, guardianwire.CodeInvalidOrder)
	}
	controlCtx, cancel := g.workContext(ctx)
	defer cancel()
	launchRef, err := guardiancontainment.ObserveLaunch(controlCtx, g.scope, message.PID)
	if err != nil {
		replyErr := g.reject(ctx, message, guardianwire.CodeStarted)
		return errors.Join(fmt.Errorf("observe started lifetime launch: %w", err), replyErr)
	}
	g.launchRefs = guardiancontainment.AppendLaunch(g.launchRefs, launchRef)
	facts := lifetimefacts.LifetimeLaunchFacts{
		Sequence:     message.Sequence,
		PID:          launchRef.PID(),
		ProcessStart: launchRef.StartToken(),
		PGID:         launchRef.PGID(),
	}
	record, err := g.options.Records.RecordLifetimeLaunchContext(controlCtx, facts)
	g.reportStageCleanup(err)
	if err != nil && controlCtx.Err() == nil {
		// A failed publication may have linked this launch before its
		// directory barrier. Replay the exact candidate so the create-once
		// writer classifies the winner and repeats the barrier, instead of
		// terminating a valid launch whose record may already be durable.
		record, err = g.options.Records.RecordLifetimeLaunchContext(controlCtx, facts)
		g.reportStageCleanup(err)
	}
	if err != nil {
		return g.rejectStartedLaunch(ctx, message, fmt.Errorf("record lifetime launch: %w", err))
	}
	if record == nil || record.Sequence != message.Sequence || record.PID != message.PID {
		return g.rejectStartedLaunch(ctx, message, errLifetimeGuardianLaunchRecord)
	}
	g.authorizedSequence = 0
	g.activeSequence = message.Sequence
	return g.reply(ctx, message, true, "")
}

func (g *Guardian) rejectStartedLaunch(ctx context.Context, message guardianwire.Message, cause error) error {
	controlCtx, cancel := g.cleanupContext(ctx)
	cleanupErr := guardiancontainment.Finalize(controlCtx, g.scope, g.launchRefs)
	cancel()
	if cleanupErr != nil {
		return errors.Join(cause, fmt.Errorf("clean up unrecorded lifetime launch: %w", cleanupErr))
	}
	// The guardian completed cleanup while it still owns the scope. Clearing
	// authorization prevents recovery from waiting for worker-side cleanup a
	// second time before it records the terminal transition.
	g.authorizedSequence = 0
	return errors.Join(cause, g.reject(ctx, message, guardianwire.CodeStarted))
}

func (g *Guardian) handleFailed(ctx context.Context, message guardianwire.Message) error {
	if err := g.requireReady(message, false); err != nil || g.authorizedSequence != message.Sequence {
		return g.reject(ctx, message, guardianwire.CodeInvalidOrder)
	}
	g.authorizedSequence = 0
	return g.reply(ctx, message, true, "")
}

func (g *Guardian) handleFinish(ctx context.Context, message guardianwire.Message) error {
	if err := g.requireReady(message, false); err != nil || g.activeSequence != message.Sequence {
		return g.reject(ctx, message, guardianwire.CodeInvalidOrder)
	}
	controlCtx, cancel := g.workContext(ctx)
	defer cancel()
	if err := g.ensureScopeEmpty(controlCtx, g.launchRefs); err != nil {
		replyErr := g.reject(ctx, message, guardianwire.CodeFinish)
		return errors.Join(fmt.Errorf("finish lifetime launch %d: %w", message.Sequence, err), replyErr)
	}
	g.activeSequence = 0
	return g.reply(ctx, message, true, "")
}

func (g *Guardian) handleTermination(ctx context.Context, message guardianwire.Message, cause string) (bool, error) {
	if err := g.requireReady(message, false); err != nil {
		return false, g.reject(ctx, message, guardianwire.CodeInvalidOrder)
	}
	g.fenced = true
	controlCtx, cancel := g.terminationContext(ctx, cause)
	defer cancel()
	if err := g.terminateAndRecord(controlCtx, cause); err != nil {
		replyErr := g.reject(ctx, message, guardianwire.CodeTermination)
		return false, errors.Join(err, replyErr)
	}
	g.terminal = true
	return true, g.reply(ctx, message, true, "")
}

func (g *Guardian) requireReady(message guardianwire.Message, begin bool) error {
	if !g.helloReceived || g.terminal || g.fenced {
		return errLifetimeGuardianOrder
	}
	if begin {
		if g.authorizedSequence != 0 || g.activeSequence != 0 {
			return errLifetimeGuardianOrder
		}
		return nil
	}
	if message.Type == guardianwire.Started || message.Type == guardianwire.Failed {
		if g.authorizedSequence == 0 || g.activeSequence != 0 {
			return errLifetimeGuardianOrder
		}
	}
	if message.Type == guardianwire.Finish && (g.authorizedSequence != 0 || g.activeSequence == 0) {
		return errLifetimeGuardianOrder
	}
	return nil
}

func (g *Guardian) reply(ctx context.Context, message guardianwire.Message, accepted bool, code string) error {
	if g.codec == nil {
		return guardiansetup.ErrInvalid
	}
	controlCtx, cancel := g.replyContext(ctx, message)
	defer cancel()
	return guardianwire.ReplyToRequest(controlCtx, g.codec, message, accepted, code)
}

func (g *Guardian) reject(ctx context.Context, message guardianwire.Message, code string) error {
	if code == "" {
		return guardiansetup.ErrInvalid
	}
	return g.reply(ctx, message, false, code)
}

func (g *Guardian) stopReader(parent context.Context, reader *guardianreader.Reader) error {
	cleanupCtx, cancel := g.cleanupContext(parent)
	defer cancel()
	return reader.Stop(cleanupCtx, g.codec)
}

func lifetimeGuardianDeadlineTimer(deadline time.Time) (*time.Timer, <-chan time.Time) {
	if deadline.IsZero() {
		return nil, nil
	}
	remaining := time.Until(deadline)
	if remaining <= 0 {
		closed := make(chan time.Time)
		close(closed)
		return nil, closed
	}
	timer := time.NewTimer(remaining)
	return timer, timer.C
}
