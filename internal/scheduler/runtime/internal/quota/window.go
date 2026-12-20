package quota

import (
	"context"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
)

// Evaluate returns the single span owed on expiry. The loop owns cursor movement.
func Evaluate(ctx context.Context, schedules contract.Store, clock interface{ Now() time.Time }, summary contract.ScheduleSummary) (*contract.SkipSpan, bool, error) {
	if summary.State != contract.StateEnabled {
		return nil, true, nil
	}
	store, ok := schedules.(contract.ReliabilityStore)
	if !ok {
		return nil, true, nil
	}
	if err := store.ReconsiderQuotaHolds(ctx, summary.Header.ScheduleID, clock.Now().UTC()); err != nil {
		return nil, false, err
	}
	hold, err := store.QuotaHold(ctx, summary.Header.ScheduleID)
	if err != nil || hold == nil {
		return nil, true, err
	}
	end := hold.Until
	now := clock.Now().UTC()
	if now.Before(end) {
		return nil, false, nil // Persist the gap once at expiry or explicit early resume.
	}
	if !end.After(summary.Cursor) {
		return nil, true, nil
	}
	return &contract.SkipSpan{From: summary.Cursor, To: end, Reason: contract.SkipQuotaExhausted}, false, nil
}
