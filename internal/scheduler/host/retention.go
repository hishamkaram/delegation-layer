package host

import (
	"context"
	"errors"
	"maps"
	"time"

	"github.com/jonboulle/clockwork"
)

// RetentionInterval separates the end of one automatic retention run from the
// start of the next. It is measured in wall-clock time, so a machine that
// slept through the due time runs once on wake, never a backlog.
const RetentionInterval = 24 * time.Hour

// retentionRecheck bounds one timer wait. Monotonic timers pause while the
// machine sleeps; rechecking the wall clock keeps next_due_at truthful.
const retentionRecheck = time.Hour

// Outcomes of one automatic retention run.
const (
	RetentionCompleted   = "completed"
	RetentionSkipped     = "skipped"
	RetentionInterrupted = "interrupted"
	// RetentionFault pauses automatic retention until the host restarts.
	RetentionFault = "fault"
)

// Retention loop states reported by status.
const (
	RetentionDisabled = "disabled"
	RetentionIdle     = "idle"
	RetentionRunning  = "running"
	RetentionPaused   = "paused"
	// RetentionUnsupported is a host that predates retention reporting.
	RetentionUnsupported = "unsupported"
	// RetentionUnknown is a report that could not be observed; Reason says why.
	RetentionUnknown = "unknown"
)

// RetentionConfig opts the host into automatic task history retention. A nil
// Run disables it. Run performs one complete prune apply and classifies it;
// the host owns only cadence, cancellation and the latest report.
type RetentionConfig struct {
	OlderThan string
	Run       func(context.Context) RetentionRun
}

func (c RetentionConfig) enabled() bool { return c.Run != nil }

type RetentionCounts struct {
	Examined       int `json:"examined"`
	Eligible       int `json:"eligible"`
	Retired        int `json:"retired"`
	Reclaimed      int `json:"reclaimed"`
	CleanupPending int `json:"cleanup_pending"`
	Refused        int `json:"refused"`
	Faulted        int `json:"faulted"`
}

// RetentionRun reports one run. The host stamps StartedAt and FinishedAt.
type RetentionRun struct {
	StartedAt  time.Time       `json:"started_at"`
	FinishedAt time.Time       `json:"finished_at"`
	Cutoff     time.Time       `json:"cutoff"`
	Outcome    string          `json:"outcome"`
	ReasonCode string          `json:"reason_code,omitempty"`
	NextAction string          `json:"next_action,omitempty"`
	Counts     RetentionCounts `json:"counts"`
	Refusals   map[string]int  `json:"refusals,omitempty"`
}

// RetentionStatus is the host's volatile retention observation. A host
// restart forgets LastRun; retirement records remain the durable evidence.
type RetentionStatus struct {
	State     string        `json:"state"`
	Reason    string        `json:"reason,omitempty"`
	OlderThan string        `json:"older_than,omitempty"`
	NextDueAt *time.Time    `json:"next_due_at,omitempty"`
	LastRun   *RetentionRun `json:"last_run,omitempty"`
}

// retentionLoop is owned by the service loop, which alone calls its methods.
// At most one run is in flight; done is non-nil exactly while it runs.
type retentionLoop struct {
	config RetentionConfig
	clock  clockwork.Clock
	timer  clockwork.Timer
	due    time.Time
	done   chan RetentionRun
	cancel context.CancelFunc
	paused bool
	// stopped is set once the host stops; no run starts afterward.
	stopped bool
	last    *RetentionRun
}

func (r *retentionLoop) start(ctx context.Context) {
	if !r.config.enabled() || r.done != nil || r.paused || r.stopped {
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan RetentionRun, 1)
	r.done, r.cancel = done, cancel
	run, clock := r.config.Run, r.clock
	go func() {
		started := clock.Now().UTC()
		result := run(runCtx)
		result.StartedAt, result.FinishedAt = started, clock.Now().UTC()
		done <- result
	}()
}

// finish records a joined run and arms the next one unless it faulted.
func (r *retentionLoop) finish(result RetentionRun) {
	r.cancel()
	r.done, r.cancel = nil, nil
	result.Refusals = maps.Clone(result.Refusals)
	r.last = &result
	if result.Outcome == RetentionFault {
		r.paused, r.due = true, time.Time{}
		return
	}
	if r.stopped {
		return
	}
	r.due = r.clock.Now().UTC().Add(RetentionInterval)
	r.arm()
}

func (r *retentionLoop) arm() {
	wait := min(r.due.Sub(r.clock.Now().UTC()), retentionRecheck)
	r.timer = r.clock.NewTimer(max(wait, 0))
}

// tick starts the run once the wall-clock due time has passed.
func (r *retentionLoop) tick(ctx context.Context) {
	r.timer.Stop()
	r.timer = nil
	if r.clock.Now().UTC().Before(r.due) {
		r.arm()
		return
	}
	r.start(ctx)
}

// stopScheduling prevents further runs and cancels the current one.
func (r *retentionLoop) stopScheduling() {
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	r.stopped, r.due = true, time.Time{}
	if r.cancel != nil {
		r.cancel()
	}
}

func (r *retentionLoop) status() RetentionStatus {
	if !r.config.enabled() {
		return RetentionStatus{State: RetentionDisabled}
	}
	status := RetentionStatus{State: RetentionIdle, OlderThan: r.config.OlderThan}
	switch {
	case r.done != nil:
		status.State = RetentionRunning
	case r.paused:
		status.State = RetentionPaused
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

// joinRetention waits for a cancelled run, answering controls meanwhile.
func (s *service) joinRetention() {
	s.retention.stopScheduling()
	for s.retention.done != nil {
		select {
		case result := <-s.retention.done:
			s.retention.finish(result)
		case request := <-s.requests:
			s.replyStopping(request)
		}
	}
}

func validRetentionStatus(status RetentionStatus) bool {
	switch status.State {
	case RetentionDisabled:
		return status.OlderThan == "" && status.NextDueAt == nil && status.LastRun == nil
	case RetentionIdle, RetentionRunning, RetentionPaused:
		return status.OlderThan != "" && (status.LastRun == nil || validRetentionRun(*status.LastRun))
	default:
		return false
	}
}

func validRetentionRun(run RetentionRun) bool {
	switch run.Outcome {
	case RetentionCompleted, RetentionSkipped, RetentionInterrupted, RetentionFault:
		return !run.StartedAt.IsZero() && !run.FinishedAt.Before(run.StartedAt)
	default:
		return false
	}
}

// ErrRetentionInvalid is a host retention report that failed validation.
var ErrRetentionInvalid = errors.New("scheduler host retention report invalid")
