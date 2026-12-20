package restartclosure

import (
	"context"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
)

// closureBound limits one attempt's wait for released
// predecessors to reap the closed daemon and exit. Their exit follows the
// daemon's own; a longer stall is reported as retryable pending, never forced.
const closureBound = 10 * time.Second

type Observer interface {
	RequireRuntimeRestartHistoricalClosure(context.Context, string) error
}

func Wait(ctx context.Context, root string, owner Observer) error {
	// The bound is checked only between observations, never inside one, so
	// its expiry cannot join an observation and turn pending into a fault.
	bound := time.NewTimer(closureBound)
	defer bound.Stop()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		err := owner.RequireRuntimeRestartHistoricalClosure(ctx, root)
		if err == nil {
			return nil
		}
		// An observation cut short by the ended operation proved nothing and
		// advanced nothing, however its reads reported the interruption; the
		// same restart repeats every check, so a genuine fault resurfaces.
		if ctx.Err() != nil {
			return restartstate.HistoricalOwnerPending(ctx, err)
		}
		if !restartstate.HistoricalWaitPendingOnly(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return restartstate.HistoricalOwnerPending(ctx, err)
		case <-bound.C:
			return restartstate.HistoricalOwnerPending(ctx, err)
		case <-ticker.C:
		}
		if ctx.Err() != nil {
			return restartstate.HistoricalOwnerPending(ctx, err)
		}
	}
}
