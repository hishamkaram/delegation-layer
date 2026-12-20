// Package cadence owns the host retention timer and the sole in-flight run.
package cadence

import (
	"context"
	"maps"
	"time"

	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
	"github.com/jonboulle/clockwork"
)

// retentionRecheck bounds one timer wait. Monotonic timers pause while the
// machine sleeps; rechecking the wall clock keeps next_due_at truthful.
const retentionRecheck = time.Hour

// Loop is owned by the service loop, which alone calls its methods.
// At most one run is in flight; done is non-nil exactly while it runs.
type Loop struct {
	config hostretention.Config
	clock  clockwork.Clock
	timer  clockwork.Timer
	due    time.Time
	done   chan hostretention.Run
	cancel context.CancelFunc
	paused bool
	// stopped is set once the host stops; no run starts afterward.
	stopped bool
	last    *hostretention.Run
}

// New prepares an idle loop. The service determines when to start it.
func New(config hostretention.Config, clock clockwork.Clock) Loop {
	return Loop{config: config, clock: clock}
}

// Results is enabled only while a run is in flight.
func (r *Loop) Results() <-chan hostretention.Run { return r.done }

// Ticks supplies only the pending wakeup, never the timer itself.
func (r *Loop) Ticks() <-chan time.Time {
	if r.timer == nil {
		return nil
	}
	return r.timer.Chan()
}

func (r *Loop) Start(ctx context.Context) {
	if !r.config.Enabled() || r.done != nil || r.paused || r.stopped {
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan hostretention.Run, 1)
	r.done, r.cancel = done, cancel
	run, clock := r.config.Run, r.clock
	go func() {
		started := clock.Now().UTC()
		result := run(runCtx)
		result.StartedAt, result.FinishedAt = started, clock.Now().UTC()
		done <- result
	}()
}

// Finish records a joined run and arms the next one unless it faulted.
func (r *Loop) Finish(result hostretention.Run) {
	r.cancel()
	r.done, r.cancel = nil, nil
	result.Refusals = maps.Clone(result.Refusals)
	r.last = &result
	if result.Outcome == hostretention.Fault {
		r.paused, r.due = true, time.Time{}
		return
	}
	if r.stopped {
		return
	}
	r.due = r.clock.Now().UTC().Add(hostretention.Interval)
	r.arm()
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

func (r *Loop) Status() hostretention.Status {
	if !r.config.Enabled() {
		return hostretention.Status{State: hostretention.Disabled}
	}
	status := hostretention.Status{State: hostretention.Idle, OlderThan: r.config.OlderThan}
	switch {
	case r.done != nil:
		status.State = hostretention.Running
	case r.paused:
		status.State = hostretention.Paused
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
