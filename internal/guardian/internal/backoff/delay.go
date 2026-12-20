package backoff

import (
	"context"
	"time"
)

const Maximum = 5 * time.Second

const Initial = 100 * time.Millisecond

const RecordDelay = 100 * time.Millisecond

func waitLifetimeWorkerRecordRetry(ctx context.Context) error {
	if ctx == nil {
		return context.Canceled
	}
	timer := time.NewTimer(RecordDelay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func RecordRetry(configured func(context.Context) error) func(context.Context) error {
	if configured != nil {
		return configured
	}
	return waitLifetimeWorkerRecordRetry
}

func Wait(ctx context.Context, delay time.Duration) error {
	if ctx == nil {
		return context.Canceled
	}
	if delay <= 0 {
		delay = Initial
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func Resolve(configured func(context.Context, time.Duration) error) func(context.Context, time.Duration) error {
	if configured != nil {
		return configured
	}
	return Wait
}

func Next(current time.Duration) time.Duration {
	if current <= 0 {
		return Initial
	}
	if current >= Maximum/2 {
		return Maximum
	}
	return current * 2
}

// waitResidentLifetimeFinalizationBackoff is the non-failing fallback for an
// injected retry wait. Finalization cannot return merely because its wait hook
// failed, and the bounded delay prevents a faulty hook from creating a busy
// loop while the guardian still owns native authority.
func Resident(delay time.Duration) {
	if delay <= 0 {
		delay = Initial
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	<-timer.C
}
