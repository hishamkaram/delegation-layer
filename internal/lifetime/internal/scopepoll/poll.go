// Package scopepoll waits for read-only observations under caller cancellation.
package scopepoll

import (
	"context"
	"fmt"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

const Interval = 10 * time.Millisecond

type Sleeper func(context.Context, time.Duration) error

func UntilEmpty(ctx context.Context, pollInterval time.Duration, empty func() (bool, error), sleep Sleeper) error {
	if ctx == nil {
		return scopeerr.ErrNilContext
	}
	if pollInterval <= 0 || empty == nil || sleep == nil {
		return fmt.Errorf("%w: invalid empty polling arguments", scopeerr.ErrInvalidRef)
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		isEmpty, err := empty()
		if err != nil {
			return err
		}
		if isEmpty {
			return nil
		}
		if err := sleep(ctx, pollInterval); err != nil {
			return err
		}
	}
}

func Sleep(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
