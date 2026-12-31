package execution

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution/expiry"
	"github.com/hishamkaram/delegation-layer/internal/execution/internal/budgetctx"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	silencepolicy "github.com/hishamkaram/delegation-layer/internal/task/silence"
)

const (
	budgetCause = "budget"
	// blockedCause ends a provider that a question holds up which nobody can
	// answer. It is not a limit that the user set, so nothing records it as a
	// timeout.
	blockedCause = lifetimerecord.LifetimeTerminationRecovery
	// blockedLimit leaves time for a provider that goes on without waiting for
	// the answer, or that stops waiting by itself.
	blockedLimit = 2 * time.Minute
)

// budgetOwner linearizes observed completion versus observed expiry. It owns
// exactly one observer, with a completion channel. Cancellation only ends the
// supervisor observation; the supervisor retains any already-started process.
type budgetOwner struct {
	mu        sync.Mutex
	clock     expiry.Clock
	deadline  time.Time
	completed bool
	// expired records the arbitration decision; prepared records that the
	// observer has durably prepared the single supervisor request.
	expired         bool
	prepared        bool
	timer           expiry.Timer
	cancel          context.CancelFunc
	workContext     context.Context
	workCancel      context.CancelFunc
	wake            chan struct{}
	preparedDone    chan struct{}
	done            chan struct{}
	stopErr         error
	cause           string
	silenceDuration time.Duration
	silenceActive   bool
	// silencePaused holds while the task waits for a person's answer.
	silencePaused bool
	// silenceSince starts the current silence window: the last output, or the
	// end of the last pause.
	silenceSince time.Time
	// blockedDeadline is set by the first report that the provider may be
	// blocked. Only the provider going on or exiting clears it.
	blockedDeadline time.Time
	exited          bool
	activity        chan struct{}
}

func armBudget(clock expiry.Clock, budget time.Duration, opts Options) (*budgetOwner, time.Time) {
	started := clock.Now()
	return armBudgetUntil(clock, started.Add(budget), opts), started
}

func armBudgetUntil(clock expiry.Clock, deadline time.Time, opts Options) *budgetOwner {
	return armBudgetUntilContext(context.Background(), clock, deadline, opts)
}

func armBudgetUntilContext(parent context.Context, clock expiry.Clock, deadline time.Time, opts Options) *budgetOwner {
	// Stop observation is independently joined by the budget owner. Stop
	// requests receive caller cancellation; native owners detach bounded cleanup.
	ctx, cancel := context.WithCancel(context.WithoutCancel(parent))
	stopContext, stopCancel := context.WithCancel(parent)
	if inherited, ok := parent.Deadline(); ok && (deadline.IsZero() || inherited.Before(deadline)) {
		deadline = inherited
	}
	workContext, workCancel := budgetctx.Bind(parent, deadline)
	var timer expiry.Timer = expiry.InactiveTimer{}
	if !deadline.IsZero() {
		timer = clock.NewTimer(max(0, deadline.Sub(clock.Now())))
	}
	b := &budgetOwner{
		clock:        clock,
		deadline:     deadline,
		timer:        timer,
		cancel:       func() { cancel(); stopCancel() },
		workContext:  workContext,
		workCancel:   workCancel,
		wake:         make(chan struct{}, 1),
		activity:     make(chan struct{}, 1),
		cause:        budgetCause,
		preparedDone: make(chan struct{}),
		done:         make(chan struct{}),
	}
	ready := make(chan struct{})
	go b.observe(ctx, stopContext, b.deadline, opts, ready)
	<-ready
	return b
}

func (b *budgetOwner) observe(observerContext, ctx context.Context, deadline time.Time, opts Options, ready chan<- struct{}) {
	defer close(b.done)
	if deadline.IsZero() {
		opts.emit("budget-unlimited")
	} else {
		opts.emit("timer-armed")
	}
	close(ready)
	if !b.awaitExpiry(observerContext, opts) {
		return
	}

	request, err := b.prepareExpiry(deadline, opts)
	b.recordStopError(err)
	if request != nil {
		requestContext := context.WithValue(ctx, budgetRequestContextMarker, true)
		b.recordStopError(request(requestContext))
	}
}

func (b *budgetOwner) prepareExpiry(deadline time.Time, opts Options) (expiry.BudgetRequest, error) {
	b.mu.Lock()
	if b.completed || b.prepared {
		b.mu.Unlock()
		return nil, nil
	}
	if !b.expired {
		b.expired = true
		opts.emit("deadline-observed")
	}
	b.workCancel()
	if opts.Stopper == nil {
		b.prepared = true
		close(b.preparedDone)
		b.mu.Unlock()
		return nil, errors.New("budget expired without a supervisor stop capability")
	}
	var request expiry.BudgetRequest
	var err error
	if b.cause == budgetCause {
		request, err = opts.Stopper.PrepareBudget(deadline)
	} else if stopper, ok := opts.Stopper.(expiry.CauseStopper); ok {
		request, err = stopper.PrepareStop(b.causeDeadline(), b.cause)
	} else {
		err = fmt.Errorf("%s expired without a cause-aware stop capability", b.cause)
	}
	b.prepared = true
	close(b.preparedDone)
	b.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return request, nil
}

// authorizeStart is the final arbitration point after policy preflight and
// immediately before Cmd.Start. The mutex defines the winner between a timer
// observation and a start authorization. Once authorization wins, the caller
// owns the one permitted start even if expiry is observed while that start is
// in progress; the supervisor stop path remains responsible for the process.
func (b *budgetOwner) authorizeStart(opts Options) error {
	return b.authorize(opts, "start-authorized")
}

// authorizeAndStart reserves the one native start while holding the budget
// mutex, then invokes the callback without the mutex. This lets the timer
// observer prepare supervisor stopping while a platform start call is blocked.
// If authorization wins first, a later expiry does not grant a second start or
// cancel the already-authorized callback; it only routes through supervision.
func (b *budgetOwner) authorizeAndStart(opts Options, start func() error) error {
	if start == nil {
		return budgetctx.ErrExpiredBeforeStart
	}
	b.mu.Lock()
	if b.completed || b.expired || b.prepared || b.observeClockExpiryLocked(opts) {
		b.mu.Unlock()
		return b.authorize(opts, "start-authorized")
	}
	if err := b.workContext.Err(); err != nil {
		b.mu.Unlock()
		return err
	}
	opts.emit("start-authorized")
	b.mu.Unlock()
	startErr := start()
	return startErr
}

func (b *budgetOwner) authorize(opts Options, event string) error {
	b.mu.Lock()
	if b.completed {
		b.mu.Unlock()
		return budgetctx.ErrExpiredBeforeStart
	}
	clockExpired := b.observeClockExpiryLocked(opts)
	if b.expired || b.prepared || clockExpired {
		if !b.expired {
			b.expired = true
			opts.emit("deadline-observed")
		}
		b.workCancel()
		prepared := b.preparedDone
		needsWake := !b.prepared
		b.mu.Unlock()
		if needsWake {
			select {
			case b.wake <- struct{}{}:
			default:
			}
		}
		<-prepared
		return budgetctx.ErrExpiredBeforeStart
	}
	if err := b.workContext.Err(); err != nil {
		b.mu.Unlock()
		return err
	}
	opts.emit(event)
	b.mu.Unlock()
	return nil
}

func (b *budgetOwner) recordStopError(err error) {
	if err == nil {
		return
	}
	b.mu.Lock()
	b.stopErr = errors.Join(b.stopErr, err)
	b.mu.Unlock()
}

func (b *budgetOwner) complete(opts Options) {
	for {
		b.mu.Lock()
		if b.completed {
			b.mu.Unlock()
			return
		}
		// A delayed timer delivery cannot let work completed after the
		// deadline cancel the observer before it records expiry.
		if !b.expired {
			b.recordElapsed(opts)
		}
		if b.expired && !b.prepared {
			prepared := b.preparedDone
			b.mu.Unlock()
			<-prepared
			continue
		}
		b.completed = true
		b.workCancel()
		b.timer.Stop()
		opts.emit("completion-observed")
		b.cancel()
		opts.emit("timer-disarmed")
		b.mu.Unlock()
		return
	}
}

func (b *budgetOwner) await() error {
	<-b.done
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stopErr
}

// awaitExpiry is the sole timer observer for wall, output-silence and blocked
// provider expiry. Activity changes only the silence deadline; it cannot revoke
// a selected stop.
func (b *budgetOwner) awaitExpiry(ctx context.Context, opts Options) bool {
	var limit expiry.Timer
	var limitC <-chan time.Time
	defer func() {
		if limit != nil {
			limit.Stop()
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-b.timer.C():
			return true
		case <-b.wake:
			return true
		case <-b.activity:
		case <-limitC:
		}
		b.mu.Lock()
		if limit != nil {
			limit.Stop()
			limit = nil
			limitC = nil
		}
		expired, remaining := b.checkLimits(opts)
		b.mu.Unlock()
		if expired {
			return true
		}
		if remaining > 0 {
			limit = b.clock.NewTimer(remaining)
			limitC = limit.C()
			// Time passes before the timer starts, and the limit can pass with it.
			if b.limitPassed() {
				b.wakeActivity()
			}
		}
	}
}

// checkLimits stops the work when a limit besides the budget has passed.
// Otherwise it returns the time to the next one, or zero without one. It needs
// mu.
func (b *budgetOwner) checkLimits(opts Options) (expired bool, remaining time.Duration) {
	if b.completed || b.expired {
		return false, 0
	}
	now := b.clock.Now()
	silent := b.silenceExpired(now)
	if silent || b.blockedExpired(now) {
		b.expired, b.cause = true, b.expiredCause(now)
		b.workCancel()
		if silent {
			opts.emit("output-silence-observed")
		} else {
			opts.emit("blocked-provider-observed")
		}
		return true, 0
	}
	if next := b.nextLimit(); !next.IsZero() {
		return false, next.Sub(now)
	}
	return false, 0
}

func (b *budgetOwner) limitPassed() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.clock.Now()
	return b.silenceExpired(now) || b.blockedExpired(now)
}

func (b *budgetOwner) configureOutputSilence(duration time.Duration) {
	b.mu.Lock()
	b.silenceDuration = duration
	b.mu.Unlock()
}

func (b *budgetOwner) providerStarted() {
	b.mu.Lock()
	if b.silenceDuration > 0 && !b.completed && !b.expired {
		b.silenceActive = true
		if b.silenceSince.IsZero() {
			b.silenceSince = b.clock.Now()
		}
	}
	b.mu.Unlock()
	b.wakeActivity()
}

func (b *budgetOwner) outputActivity() {
	b.mu.Lock()
	if b.silenceDuration > 0 && !b.completed && !b.expired {
		now := b.clock.Now()
		// Delayed timer delivery cannot let overdue output renew an elapsed window.
		if !b.silenceExpired(now) {
			b.silenceSince = now
		}
	}
	b.mu.Unlock()
	b.wakeActivity()
}

// providerWaited drops the limits that only a running provider can break. A
// limit that already elapsed is recorded first, so exiting late cannot revive
// the task, and a recorded one keeps the deadline that its stop reports.
func (b *budgetOwner) providerWaited(opts Options) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.exited = true
	if b.completed || b.expired || b.recordElapsed(opts) {
		return
	}
	b.silenceActive = false
	b.blockedDeadline = time.Time{}
	b.wakeActivity()
}

// setSilencePaused stops counting silence while a person's answer is awaited
// and starts a full window when the wait ends. The budget keeps running. A
// limit that already elapsed is recorded first, so a pause cannot revive it.
func (b *budgetOwner) setSilencePaused(paused bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.silenceDuration == 0 || b.completed || b.expired || b.silencePaused == paused {
		return
	}
	if b.recordElapsed(Options{}) {
		return
	}
	b.silencePaused = paused
	if !paused {
		b.silenceSince = b.clock.Now()
	}
	b.wakeActivity()
}

// providerBlocked starts the fixed limit for a provider that may never go on.
// Until it goes on, further reports cannot extend the limit.
func (b *budgetOwner) providerBlocked() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.exited || !b.blockedDeadline.IsZero() || b.completed || b.expired {
		return
	}
	b.blockedDeadline = b.clock.Now().Add(blockedLimit)
	b.wakeActivity()
}

// providerResumed drops the limit of a blocked provider. A limit that already
// elapsed is recorded first, so going on late cannot revive the task.
func (b *budgetOwner) providerResumed() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.blockedDeadline.IsZero() || b.completed || b.expired {
		return
	}
	if b.blockedExpired(b.clock.Now()) && b.recordElapsed(Options{}) {
		return
	}
	b.blockedDeadline = time.Time{}
	b.wakeActivity()
}

// expiredLimit returns the cause of the limit that ended the task, or "".
func (b *budgetOwner) expiredLimit() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.expired {
		return ""
	}
	return b.cause
}

func (b *budgetOwner) wakeActivity() {
	select {
	case b.activity <- struct{}{}:
	default:
	}
}

// Authorization and completion cannot let delayed timer delivery extend an
// elapsed deadline. The caller holds mu; wall expiry wins a simultaneous tie.
func (b *budgetOwner) observeClockExpiryLocked(opts Options) bool {
	cause := b.expiredCause(b.clock.Now())
	if cause == "" {
		return false
	}
	if !b.expired {
		b.expired, b.cause = true, cause
		b.workCancel()
		opts.emit("deadline-observed")
	}
	return true
}

// recordElapsed records a limit that has passed and wakes the timer observer,
// whose own timer may not have been delivered yet. It needs mu.
func (b *budgetOwner) recordElapsed(opts Options) bool {
	if !b.observeClockExpiryLocked(opts) {
		return false
	}
	select {
	case b.wake <- struct{}{}:
	default:
	}
	return true
}

// The rules below read state guarded by mu.

// expiredCause names the limit that has passed. The limits that the user set
// win over the blocked one, and the budget wins over all.
func (b *budgetOwner) expiredCause(now time.Time) string {
	switch {
	case b.wallExpired(now):
		return budgetCause
	case b.silenceExpired(now):
		return silencepolicy.StopCauseOutputSilence
	case b.blockedExpired(now):
		return blockedCause
	}
	return ""
}

// causeDeadline is the elapsed deadline of a cause other than the budget.
func (b *budgetOwner) causeDeadline() time.Time {
	if b.cause == blockedCause {
		return b.blockedDeadline
	}
	return b.silenceDeadline()
}

// nextLimit is the nearest running deadline besides the budget, if any.
func (b *budgetOwner) nextLimit() time.Time {
	if b.silenceCounting() && (b.blockedDeadline.IsZero() || b.silenceDeadline().Before(b.blockedDeadline)) {
		return b.silenceDeadline()
	}
	return b.blockedDeadline
}

func (b *budgetOwner) blockedExpired(now time.Time) bool {
	return !b.blockedDeadline.IsZero() && !now.Before(b.blockedDeadline)
}

func (b *budgetOwner) silenceCounting() bool {
	return b.silenceDuration > 0 && b.silenceActive && !b.silencePaused
}

func (b *budgetOwner) silenceDeadline() time.Time {
	return b.silenceSince.Add(b.silenceDuration)
}

func (b *budgetOwner) silenceExpired(now time.Time) bool {
	return b.silenceCounting() && !now.Before(b.silenceDeadline())
}

func (b *budgetOwner) wallExpired(now time.Time) bool {
	return !b.deadline.IsZero() && !now.Before(b.deadline)
}
