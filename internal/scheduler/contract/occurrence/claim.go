package occurrence

import (
	"errors"
	"fmt"
	"time"

	scheduleinstant "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/instant"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract/internal/scheduleid"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

// Claim asks to reserve the occurrence of ScheduleID at Due for the caller's
// new TaskID. One transaction inserts the armed occurrence and advances the
// cursor from ExpectedCursor to Due, so Due must be after ExpectedCursor.
type Claim struct {
	ScheduleID     string
	ExpectedCursor time.Time
	Due            time.Time
	TaskID         string
	ArmedAt        time.Time
}

// ValidateClaim checks a claim before the store attempts it.
func ValidateClaim(claim Claim) error {
	if err := scheduleid.Validate(claim.ScheduleID); err != nil {
		return err
	}
	if err := recordid.ValidateTaskID(claim.TaskID); err != nil {
		return fmt.Errorf("occurrence task id: %w", err)
	}
	if err := scheduleinstant.ValidateInstant("claim expected cursor", claim.ExpectedCursor); err != nil {
		return err
	}
	if err := scheduleinstant.ValidateInstant("occurrence due", claim.Due); err != nil {
		return err
	}
	if !claim.Due.After(claim.ExpectedCursor) {
		return errors.New("occurrence due time must be after the expected cursor")
	}
	return scheduleinstant.ValidateInstant("occurrence armed_at", claim.ArmedAt)
}

// ClaimOutcome classifies a claim attempt. The zero value is ClaimUnknown, so
// an unassigned outcome never authorizes anything.
type ClaimOutcome uint8

const (
	// ClaimUnknown: the commit outcome is uncertain or the attempt failed.
	ClaimUnknown ClaimOutcome = iota
	// ClaimExisting: the due time is already claimed; TaskID names that
	// occurrence for observation only.
	ClaimExisting
	// ClaimNewlyCommitted: this call committed the claim for the requested TaskID.
	ClaimNewlyCommitted
)

// ClaimResult is the store's answer to a claim.
type ClaimResult struct {
	Outcome ClaimOutcome
	TaskID  string
}

// AuthorizesInvocation reports whether the caller may make its one downstream
// invocation. Only a claim this call newly committed does; an existing or
// uncertain claim never does, even when a later read shows the caller's row.
func (r ClaimResult) AuthorizesInvocation() bool {
	switch r.Outcome {
	case ClaimNewlyCommitted:
		return true
	case ClaimUnknown, ClaimExisting:
		return false
	default:
		return false
	}
}
