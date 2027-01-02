package infrastructure

import (
	"context"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startcontention"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

const (
	// contendedStartInterval paces the tries of a command that waits for
	// another one. A new supervisor takes seconds to start.
	contendedStartInterval = 200 * time.Millisecond
	// contendedStartReserve is the time a waiting command keeps back. Its caller
	// can sit behind a relay with the same deadline and must still get the
	// answer. Short limits keep back only their contendedStartReserveShare.
	contendedStartReserve      = 2 * time.Second
	contendedStartReserveShare = 5
)

// establishContended waits while another command starts the supervisor. Waiting
// is the same as arriving later: each try is complete and carries nothing over,
// and every descriptor of the last one is closed before the pause. It ends with
// the first try that starts, joins or finds an owner, or fails for another reason.
func establishContended(ctx context.Context, target *taskdir.Store, request EstablishmentRequest, source capturedEstablishment, native producerNative) (*StartupAttempt, error) {
	end := contendedStartEnd(ctx, request.Deadline, time.Now())
	acquire := TryAcquireLease
	if request.Initial.Kind == infrastartup.InitialUpgradePreflight {
		acquire = tryAcquireExistingLease
	}
	// A restart replaces one exact owner. Another command's owner is not its
	// successor, so its caller decides again instead of waiting here.
	waits := request.Initial.Kind != infrastartup.InitialRuntimeRestart
	for {
		attempt, err := establishOnce(ctx, target, request, source, native, acquire)
		if attempt != nil && attempt.occupied && waits {
			attempt.contendedEnd = end
		}
		if attempt != nil || !startcontention.Only(err) {
			return attempt, err
		}
		if !waits || !time.Now().Add(contendedStartInterval).Before(end) {
			return nil, err
		}
		if pauseErr := pauseContendedStart(ctx); pauseErr != nil {
			return nil, pauseErr
		}
		// The first try already made the lock file durable. Later ones only open
		// it, so that waiting commands do not flush the disk five times a second.
		acquire = tryAcquireExistingLease
	}
}

// contendedStartEnd returns the time after which no further try begins and a
// joined start is no longer waited for.
func contendedStartEnd(ctx context.Context, deadline, now time.Time) time.Time {
	if limit, finite := ctx.Deadline(); finite && limit.Before(deadline) {
		deadline = limit
	}
	return deadline.Add(-min(contendedStartReserve, deadline.Sub(now)/contendedStartReserveShare))
}

func pauseContendedStart(ctx context.Context) error {
	timer := time.NewTimer(contendedStartInterval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
