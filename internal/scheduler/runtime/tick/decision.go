package tick

import (
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/recurrence"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

const (
	// ClaimWindow permits ordinary timer jitter without accumulating a backlog.
	ClaimWindow = 5 * time.Second
)

type Decision struct {
	Due  time.Time
	Skip *contract.SkipSpan
	Hold bool
}

type Input struct {
	Summary            contract.ScheduleSummary
	Startup            time.Time
	Now                time.Time
	Held               time.Time
	Active             *scheduleoccurrence.Occurrence
	AdmissionAvailable bool
}

func WithinClaimWindow(now, due time.Time) bool {
	return !now.Before(due) && !windowElapsed(now, due)
}

func windowElapsed(now, due time.Time) bool { return !now.Before(due.Add(ClaimWindow)) }

// Decide uses the recurrence owner's calendar semantics. A compact skip
// advances straight to the watermark; it never enumerates historical minutes.
func Decide(input Input) (Decision, error) {
	summary := input.Summary
	if summary.State != contract.StateEnabled {
		return Decision{}, nil
	}
	due, err := recurrence.Next(summary.Header.Cron, summary.Header.Timezone, summary.Cursor)
	if err != nil {
		return Decision{}, err
	}
	if !due.After(input.Startup) {
		return skippedTick(summary.Cursor, input.Startup, contract.SkipMissedUnavailable), nil
	}
	if due.After(input.Now) {
		return Decision{}, nil
	}
	if windowElapsed(input.Now, due) {
		if due.Equal(input.Held) {
			if input.Active == nil && !input.AdmissionAvailable {
				return skippedTick(summary.Cursor, due, contract.SkipMissedCapacity), nil
			}
			return skippedTick(summary.Cursor, due, blockerReason(input.Active)), nil
		}
		return skippedTick(summary.Cursor, input.Now.Add(-ClaimWindow), contract.SkipMissedUnavailable), nil
	}
	if input.Active == nil && !input.AdmissionAvailable {
		return skippedTick(summary.Cursor, due, contract.SkipMissedCapacity), nil
	}
	return Decision{Due: due, Hold: input.Active != nil}, nil
}

func skippedTick(from, to time.Time, reason contract.SkipReason) Decision {
	return Decision{Skip: &contract.SkipSpan{From: from, To: to, Reason: reason}}
}

func blockerReason(active *scheduleoccurrence.Occurrence) contract.SkipReason {
	if active == nil {
		return contract.SkipMissedUnavailable
	}
	if active.Observation != nil && active.Observation.Admission == task.AdmissionAdmitted {
		return contract.SkipOverlapActive
	}
	return contract.SkipBlockedUncertain
}
