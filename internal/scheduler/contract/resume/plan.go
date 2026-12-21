package resume

import (
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	schedulequota "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/quota"

	scheduleinstant "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/instant"
)

// PlanOperationalResume preserves a forward-only cursor while accounting once
// for the paused or quota-held interval. A clock rollback never invents a span.
func PlanOperationalResume(state contract.State, cursor, now time.Time, hold *schedulequota.QuotaHold) (*contract.SkipSpan, error) {
	if err := contract.ValidateState(state); err != nil {
		return nil, err
	}
	if err := scheduleinstant.ValidateInstant("resume cursor", cursor); err != nil {
		return nil, err
	}
	if err := scheduleinstant.ValidateInstant("resume now", now); err != nil {
		return nil, err
	}
	if state == contract.StateDeleted {
		return nil, contract.ErrConflict
	}
	if state == contract.StateEnabled && hold == nil {
		return nil, contract.ErrConflict
	}
	end := now
	reason := contract.SkipPaused
	if state == contract.StateEnabled {
		reason = contract.SkipQuotaExhausted
		if hold.Until.Before(end) {
			end = hold.Until
		}
	}
	if !end.After(cursor) {
		return nil, nil
	}
	return &contract.SkipSpan{From: cursor, To: end, Reason: reason}, nil
}
