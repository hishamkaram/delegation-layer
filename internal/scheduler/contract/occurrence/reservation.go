package occurrence

import (
	"fmt"
	"time"

	scheduleinstant "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/instant"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract/internal/scheduleid"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

// Occurrence is one armed reservation, keyed by its task ID. The task's own
// files stay authoritative for its outcome; Observation is only a cache.
type Occurrence struct {
	TaskID      string
	ScheduleID  string
	Due         time.Time
	ArmedAt     time.Time
	Observation *Observation
	// Result is the scheduler-owned cached result, never a fresh task read.
	Result  *ResultFact
	Attempt *AttemptFailure
	// Release is nil while the occurrence is the schedule's active reservation.
	Release *Release
}

// ValidateOccurrence checks a stored occurrence.
func ValidateOccurrence(o Occurrence) error {
	if err := recordid.ValidateTaskID(o.TaskID); err != nil {
		return fmt.Errorf("occurrence task id: %w", err)
	}
	if err := scheduleid.Validate(o.ScheduleID); err != nil {
		return err
	}
	if err := scheduleinstant.ValidateInstant("occurrence due", o.Due); err != nil {
		return err
	}
	if err := scheduleinstant.ValidateInstant("occurrence armed_at", o.ArmedAt); err != nil {
		return err
	}
	if o.Observation != nil {
		if err := ValidateObservation(*o.Observation); err != nil {
			return err
		}
	}
	if o.Result != nil {
		if o.Result.TaskID != o.TaskID {
			return fmt.Errorf("%w: result task", taskfault.ErrIdentityMismatch)
		}
		if err := ValidateResultFact(*o.Result); err != nil {
			return err
		}
	}
	if o.Attempt != nil {
		if err := ValidateAttempt(*o.Attempt); err != nil {
			return err
		}
	}
	if o.Release != nil {
		return ValidateRelease(*o.Release)
	}
	return nil
}

// Clone returns an occurrence whose optional facts no longer alias the input.
func (o Occurrence) Clone() Occurrence {
	if o.Result != nil {
		result := *o.Result
		o.Result = &result
	}
	if o.Observation != nil {
		observation := *o.Observation
		o.Observation = &observation
	}
	if o.Attempt != nil {
		attempt := *o.Attempt
		o.Attempt = &attempt
	}
	if o.Release != nil {
		release := *o.Release
		o.Release = &release
	}
	return o
}

// SameOccurrence compares immutable claim identity, excluding observed facts.
func SameOccurrence(left, right Occurrence) bool {
	return left.TaskID == right.TaskID && left.ScheduleID == right.ScheduleID &&
		left.Due.Equal(right.Due) && left.ArmedAt.Equal(right.ArmedAt)
}

// ClaimedOccurrence projects the reservation as armed, before any observations.
func ClaimedOccurrence(claim Claim) Occurrence {
	return Occurrence{TaskID: claim.TaskID, ScheduleID: claim.ScheduleID, Due: claim.Due, ArmedAt: claim.ArmedAt}
}
