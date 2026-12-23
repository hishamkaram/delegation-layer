// Package retention defines the automatic retention request and its validated status report.
package retention

import (
	"context"
	"errors"
	"regexp"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/retention"
)

// Interval separates the end of one automatic retention run from the
// start of the next. It is measured in wall-clock time, so a machine that
// slept through the due time runs once on wake, never a backlog.
const Interval = 24 * time.Hour

// PolicyWriteUnconfirmed fences an upgrade before the coordinator can
// cancel work when the joined retention session could not be transferred.
const PolicyWriteUnconfirmed = "retention_policy_write_unconfirmed"

// These pauses can occur without a completed run or a runner fault.
const (
	UpgradeUnverified      = "retention_upgrade_unverified"
	StartUnconfirmed       = "retention_start_unconfirmed"
	FinishUnconfirmed      = "retention_finish_unconfirmed"
	ObservationUnconfirmed = "retention_observation_unconfirmed"
	ReviewEvidence         = "review_retirement_evidence"
)

// Outcomes of one automatic retention run.
const (
	Completed   = "completed"
	Skipped     = "skipped"
	Interrupted = "interrupted"
	// Fault pauses the session, or a saved policy until explicitly reactivated.
	Fault = "fault"
)

// Source names the effective policy. Empty means the source could not be
// observed, including a reply from a host that predates source reporting.
type Source string

const (
	Off       Source = "disabled"
	Temporary Source = "temporary"
	Saved     Source = "saved"
)

// Matches checks the shape of an authenticated selection. The schedule owner
// validates the age itself before using it to start work.
func (s Source) Matches(age string) bool {
	switch s {
	case Off:
		return age == ""
	case Temporary, Saved:
		return age != ""
	default:
		return false
	}
}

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

// Request is resolved under the scheduler's exclusive host lease. Configure
// binds the selected, validated age to the existing automatic prune runner.
type Request struct {
	OlderThan string
	Save      bool
	Disable   bool
	Configure func(olderThan string, age time.Duration) Config
}

// Config opts the host into automatic task history retention. A nil
// Run disables it. The prune owner must call beforeApply exactly once after
// winning the cycle and verifying the root, before changing history. A
// failed checkpoint refuses the apply. Preflight refusals never call it.
type Config struct {
	OlderThan string
	Run       func(ctx context.Context, beforeApply func(context.Context) error) Run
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

// Status is the host's current observation. Retirement records remain the
// durable evidence of deletions even when a saved policy retains LastRun.
type Status struct {
	State      string     `json:"state"`
	Source     Source     `json:"source,omitempty"`
	Reason     string     `json:"reason,omitempty"`
	NextAction string     `json:"next_action,omitempty"`
	OlderThan  string     `json:"older_than,omitempty"`
	NextDueAt  *time.Time `json:"next_due_at,omitempty"`
	LastRun    *Run       `json:"last_run,omitempty"`
}

// Valid checks the historical report before any source information is added.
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

var reportToken = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// ValidRun checks the same completed observation on disk and on the v2 wire.
// Reclamation can include prior runs, so its count is independent of retirements.
func ValidRun(run Run) bool {
	if !validRetentionRun(run) || run.FinishedAt.IsZero() {
		return false
	}
	if run.ReasonCode != "" && !reportToken.MatchString(run.ReasonCode) ||
		run.NextAction != "" && !reportToken.MatchString(run.NextAction) {
		return false
	}
	c := run.Counts
	if min(c.Examined, c.Eligible, c.Retired, c.Reclaimed, c.CleanupPending, c.Refused, c.Faulted) < 0 {
		return false
	}
	if c.Retired > c.Examined || c.Eligible > c.Examined || c.Refused > c.Examined-c.Eligible {
		return false
	}
	remaining := c.Refused
	for reason, count := range run.Refusals {
		if !reportToken.MatchString(reason) || count <= 0 || count > remaining {
			return false
		}
		remaining -= count
	}
	return remaining == 0
}

// ValidPreflight admits only observations made before any history mutation.
func ValidPreflight(run Run) bool {
	return ValidRun(run) && run.Outcome != Completed && run.Counts.Retired == 0 && run.Counts.Reclaimed == 0
}

// ValidObservation checks the additional facts required of a source-aware
// host. An unreadable policy carries explicit guidance and no inferred age.
func ValidObservation(status Status) bool {
	if status.State == Unknown {
		return status.Source == "" && status.OlderThan == "" && status.NextDueAt == nil && status.LastRun == nil &&
			reportToken.MatchString(status.Reason) && reportToken.MatchString(status.NextAction)
	}
	if !Valid(status) || !status.Source.Matches(status.OlderThan) || !validCadence(status) {
		return false
	}
	if status.State == Paused {
		return validPause(status)
	}
	return status.Reason == "" && status.NextAction == "" &&
		(status.LastRun == nil || status.LastRun.Outcome != Fault)
}

func validPause(status Status) bool {
	if !reportToken.MatchString(status.Reason) || !reportToken.MatchString(status.NextAction) {
		return false
	}
	switch status.Reason {
	case StartUnconfirmed, FinishUnconfirmed:
		return status.NextAction == ReviewEvidence
	case ObservationUnconfirmed, UpgradeUnverified:
		return status.NextAction == "stop_and_report"
	default:
		return status.Source == Saved || status.LastRun != nil && status.LastRun.Outcome == Fault
	}
}

func validCadence(status Status) bool {
	if status.OlderThan != "" {
		if _, err := retention.ParseAge(status.OlderThan); err != nil {
			return false
		}
	}
	if status.NextDueAt != nil {
		if status.State != Idle || status.LastRun == nil || !status.NextDueAt.Equal(status.LastRun.FinishedAt.Add(Interval)) {
			return false
		}
	}
	return status.LastRun == nil || ValidRun(*status.LastRun)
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
