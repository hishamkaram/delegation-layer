// Package cadence owns the host retention timer and the sole in-flight run.
package cadence

import (
	"context"
	"maps"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/maintenance"
	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/jonboulle/clockwork"
)

// retentionRecheck bounds one timer wait. Monotonic timers pause while the
// machine sleeps; rechecking the wall clock keeps next_due_at truthful.
const retentionRecheck = time.Hour

// Loop is owned by the service loop, which alone calls its methods.
// At most one run is in flight; done is non-nil exactly while it runs.
type Loop struct {
	config  hostretention.Config
	source  hostretention.Source
	clock   clockwork.Clock
	timer   clockwork.Timer
	due     time.Time
	done    chan completion
	cancel  context.CancelFunc
	hold    func() (bool, error)
	session *maintenance.Session
	reason  string
	action  string
	// stopped is set once the host stops; no run starts afterward.
	stopped bool
	last    *hostretention.Run
}

type completion struct {
	run     *hostretention.Run
	failure string
}

// New restores only the timer selected by the session owner. A temporary
// override never advances a saved timer, even if the two ages are equal.
func New(session *maintenance.Session, clock clockwork.Clock, hold func() (bool, error)) Loop {
	r := Loop{config: session.Config, source: session.Source, clock: clock, hold: hold}
	if session.Config.Enabled() {
		r.session = session
		r.last = session.Last
		if session.PauseReason != "" {
			r.pause(session.PauseReason)
		} else if r.last != nil {
			r.afterRun()
		}
	}
	return r
}

// Unavailable reports a damaged or unreadable policy without inventing an
// age, and keeps maintenance off while the scheduler continues serving.
func Unavailable(reason string) Loop {
	return Loop{reason: reason, action: "stop_and_report"}
}

// Results is enabled only while a run is in flight.
func (r *Loop) Results() <-chan completion { return r.done }

// Ticks supplies only the pending wakeup, never the timer itself.
func (r *Loop) Ticks() <-chan time.Time {
	if r.timer == nil {
		return nil
	}
	return r.timer.Chan()
}

func (r *Loop) Start(ctx context.Context) {
	if !r.config.Enabled() || r.done != nil || r.reason != "" || r.stopped || r.timer != nil || ctx.Err() != nil {
		return
	}
	if r.clock.Now().UTC().Before(r.due) {
		r.arm()
		return
	}
	if r.hold != nil {
		wait, err := r.hold()
		if err != nil {
			r.pause(hostretention.UpgradeUnverified)
			return
		}
		if wait {
			// The replacement must be able to answer readiness probes while
			// the installation owner finishes all participants.
			r.timer = r.clock.NewTimer(time.Second)
			return
		}
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan completion, 1)
	r.done, r.cancel = done, cancel
	run, clock, session := r.config, r.clock, r.session
	go func() { done <- runCycle(runCtx, clock, run, session) }()
}

func runCycle(runCtx context.Context, clock clockwork.Clock, config hostretention.Config, session *maintenance.Session) completion {
	started := clock.Now().UTC()
	attempt := activation{session: session, started: started}
	result := hostretention.Run{Outcome: hostretention.Interrupted}
	if runCtx.Err() == nil {
		result = config.Run(runCtx, func(ctx context.Context) error {
			if err := runCtx.Err(); err != nil {
				return err
			}
			return attempt.beforeApply(ctx)
		})
	}
	result.StartedAt, result.FinishedAt = started, clock.Now().UTC()
	// Wall time may move backwards. Never schedule an earlier retry because
	// of rollback and never relax validation for externally supplied times.
	if result.FinishedAt.Before(started) {
		result.FinishedAt = started
	}
	result.Refusals = maps.Clone(result.Refusals)
	// H remains held through this bounded final transaction, even during
	// cancellation at logout or during an upgrade pause.
	return attempt.finish(context.WithoutCancel(runCtx), result)
}

// The single cycle worker owns this synchronous callback until Run returns.
type activation struct {
	session                   *maintenance.Session
	started                   time.Time
	called, active, uncertain bool
}

func (a *activation) beforeApply(ctx context.Context) error {
	if a.called || ctx == nil {
		a.uncertain = true
		return hostretention.ErrInvalid
	}
	a.called = true
	if err := ctx.Err(); err != nil {
		return err
	}
	if a.session != nil {
		if err := a.session.Begin(ctx, a.started); err != nil {
			a.uncertain = ctx.Err() == nil || !prooferr.ContextInterruptionOnly(err)
			return err
		}
	}
	a.active = true
	return nil
}

func (a *activation) finish(ctx context.Context, result hostretention.Run) completion {
	if a.uncertain {
		return completion{failure: hostretention.StartUnconfirmed}
	}
	if !a.active && !hostretention.ValidPreflight(result) {
		return completion{failure: hostretention.ObservationUnconfirmed}
	}
	if a.active && !hostretention.ValidRun(result) {
		return completion{failure: hostretention.FinishUnconfirmed}
	}
	if a.session != nil {
		if a.active {
			if err := a.session.End(ctx, result); err != nil {
				return completion{run: &result, failure: hostretention.FinishUnconfirmed}
			}
		} else if err := a.session.Observe(ctx, result); err != nil {
			return completion{run: &result, failure: hostretention.ObservationUnconfirmed}
		}
	}
	return completion{run: &result}
}

// Finish records a joined run and arms the next one unless it faulted.
func (r *Loop) Finish(result completion) {
	r.cancel()
	r.done, r.cancel = nil, nil
	if result.run != nil {
		r.last = result.run
	}
	if result.failure != "" {
		r.pause(result.failure)
		return
	}
	r.afterRun()
	if !r.due.IsZero() {
		r.arm()
	}
}

func (r *Loop) afterRun() {
	if r.last.Outcome == hostretention.Fault {
		r.pause(r.last.ReasonCode)
		return
	}
	r.due = time.Time{}
	if !r.stopped {
		r.due = r.last.FinishedAt.Add(hostretention.Interval)
	}
}

func (r *Loop) pause(reason string) {
	r.due = time.Time{}
	r.reason = reason
	if r.reason == "" {
		r.reason = "retention_run_failed"
	}
	r.action = "stop_and_report"
	if reason == hostretention.FinishUnconfirmed || reason == hostretention.StartUnconfirmed {
		r.action = hostretention.ReviewEvidence
	} else if r.source == hostretention.Saved && reason != hostretention.UpgradeUnverified && reason != hostretention.ObservationUnconfirmed {
		r.action = "review_and_reenable_retention"
	}
}

func (r *Loop) arm() {
	wait := min(r.due.Sub(r.clock.Now().UTC()), retentionRecheck)
	r.timer = r.clock.NewTimer(max(wait, 0))
}

// Tick starts the run once the wall-clock due time has passed.
func (r *Loop) Tick(ctx context.Context) {
	r.timer.Stop()
	r.timer = nil
	if r.clock.Now().UTC().Before(r.due) {
		r.arm()
		return
	}
	r.Start(ctx)
}

// StopScheduling prevents further runs and cancels the current one.
func (r *Loop) StopScheduling() {
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	r.stopped, r.due = true, time.Time{}
	if r.cancel != nil {
		r.cancel()
	}
}

// Transfer seals the final pause, including one observed while joining.
// The stopped loop stays immutable so status can be read during the write.
func (r *Loop) Transfer(ctx context.Context) error {
	if !r.stopped || r.done != nil {
		return hostretention.ErrInvalid
	}
	if r.session == nil {
		return nil
	}
	return r.session.Transfer(ctx, r.reason)
}

// TransferFailed keeps the stopped loop paused if its host must return to
// service. A more specific failure from the joined cycle takes precedence.
func (r *Loop) TransferFailed() {
	if r.reason == "" {
		r.pause(hostretention.UpgradeUnverified)
	}
}

func (r *Loop) Status() hostretention.Status {
	if !r.config.Enabled() {
		if r.reason != "" {
			return hostretention.Status{State: hostretention.Unknown, Reason: r.reason, NextAction: r.action}
		}
		return hostretention.Status{State: hostretention.Disabled, Source: r.source}
	}
	status := hostretention.Status{State: hostretention.Idle, OlderThan: r.config.OlderThan, Source: r.source}
	switch {
	case r.done != nil:
		status.State = hostretention.Running
	case r.reason != "":
		status.State = hostretention.Paused
		status.Reason, status.NextAction = r.reason, r.action
	case !r.due.IsZero():
		due := r.due
		status.NextDueAt = &due
	}
	if r.last != nil {
		last := *r.last
		last.Refusals = maps.Clone(last.Refusals)
		status.LastRun = &last
	}
	return status
}
