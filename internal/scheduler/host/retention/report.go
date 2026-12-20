// Package retention defines the automatic retention request and its validated status report.
package retention

import (
	"context"
	"errors"
	"time"
)

// Interval separates the end of one automatic retention run from the
// start of the next. It is measured in wall-clock time, so a machine that
// slept through the due time runs once on wake, never a backlog.
const Interval = 24 * time.Hour

// Outcomes of one automatic retention run.
const (
	Completed   = "completed"
	Skipped     = "skipped"
	Interrupted = "interrupted"
	// Fault pauses automatic retention until the host restarts.
	Fault = "fault"
)

// Retention loop states reported by status.
const (
	Disabled = "disabled"
	Idle     = "idle"
	Running  = "running"
	Paused   = "paused"
	// Unsupported is a host that predates retention reporting.
	Unsupported = "unsupported"
	// Unknown is a report that could not be observed; Reason says why.
	Unknown = "unknown"
)

// Config opts the host into automatic task history retention. A nil
// Run disables it. Run performs one complete prune apply and classifies it;
// the host owns only cadence, cancellation and the latest report.
type Config struct {
	OlderThan string
	Run       func(context.Context) Run
}

func (c Config) Enabled() bool { return c.Run != nil }

type Counts struct {
	Examined       int `json:"examined"`
	Eligible       int `json:"eligible"`
	Retired        int `json:"retired"`
	Reclaimed      int `json:"reclaimed"`
	CleanupPending int `json:"cleanup_pending"`
	Refused        int `json:"refused"`
	Faulted        int `json:"faulted"`
}

// Run reports one run. The host stamps StartedAt and FinishedAt.
type Run struct {
	StartedAt  time.Time      `json:"started_at"`
	FinishedAt time.Time      `json:"finished_at"`
	Cutoff     time.Time      `json:"cutoff"`
	Outcome    string         `json:"outcome"`
	ReasonCode string         `json:"reason_code,omitempty"`
	NextAction string         `json:"next_action,omitempty"`
	Counts     Counts         `json:"counts"`
	Refusals   map[string]int `json:"refusals,omitempty"`
}

// Status is the host's volatile retention observation. A host
// restart forgets LastRun; retirement records remain the durable evidence.
type Status struct {
	State     string     `json:"state"`
	Reason    string     `json:"reason,omitempty"`
	OlderThan string     `json:"older_than,omitempty"`
	NextDueAt *time.Time `json:"next_due_at,omitempty"`
	LastRun   *Run       `json:"last_run,omitempty"`
}

func Valid(status Status) bool {
	switch status.State {
	case Disabled:
		return status.OlderThan == "" && status.NextDueAt == nil && status.LastRun == nil
	case Idle, Running, Paused:
		return status.OlderThan != "" && (status.LastRun == nil || validRetentionRun(*status.LastRun))
	default:
		return false
	}
}

func validRetentionRun(run Run) bool {
	switch run.Outcome {
	case Completed, Skipped, Interrupted, Fault:
		return !run.StartedAt.IsZero() && !run.FinishedAt.Before(run.StartedAt)
	default:
		return false
	}
}

// ErrInvalid is a host retention report that failed validation.
var ErrInvalid = errors.New("scheduler host retention report invalid")
