package infrastructure

import (
	"context"
	"fmt"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupstatus"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startcontention"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

const ownerContactObservationInterval = 10 * time.Millisecond

// WaitForContact observes this accepted attempt until native contact or failure.
// It never selects another owner, starts work or renews the caller's deadline.
// A start that another command still has in progress ends it a little earlier.
func (a *StartupAttempt) WaitForContact(ctx context.Context) error {
	ticker := time.NewTicker(ownerContactObservationInterval)
	defer ticker.Stop()
	return a.waitForContact(ctx, ticker.C)
}

func (a *StartupAttempt) waitForContact(ctx context.Context, ticks <-chan time.Time) error {
	done := a.NativeCompletion()
	for {
		contacted, err := a.Observe(ctx)
		if a.contendedStartUnfinished(contacted, err) {
			return startcontention.InProgress(fmt.Errorf("%w: joined infrastructure startup has no owner yet", task.ErrLockBusy))
		}
		if err != nil {
			return err
		}
		select {
		case <-done:
			return a.completedBeforeContact(ctx)
		default:
		}
		if contacted {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-done:
			return a.completedBeforeContact(ctx)
		case <-ticks:
		}
	}
}

// contendedStartUnfinished reports that only time ended the wait for another
// command's start: its record expired unassumed, or it is still pending at the
// end of this command's own wait. Every other observation keeps its meaning.
func (a *StartupAttempt) contendedStartUnfinished(contacted bool, err error) bool {
	if a.contendedEnd.IsZero() || contacted {
		return false
	}
	if err != nil {
		return prooferr.ExactCause(err, startupstatus.ErrUnassumedExpired)
	}
	return !time.Now().Before(a.contendedEnd)
}

func (a *StartupAttempt) completedBeforeContact(ctx context.Context) error {
	_, observeErr := a.Observe(ctx)
	waitErr, _ := a.NativeWaitError()
	return prooferr.Classify(fmt.Errorf("%w: accepted owner child exited before contact", infraorigin.ErrIdentity), observeErr, waitErr)
}
