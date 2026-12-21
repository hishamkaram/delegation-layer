package monitor

import (
	"context"
	"time"
)

// Policy constants. They are locked by the approved resource-admission plan.
const (
	// sampleInterval is the spacing of sampling ticks.
	sampleInterval = time.Second
	// checkBudget is the sampling budget of one check. It bounds waits and
	// tick boundaries; it does not preempt a blocked operating-system read.
	checkBudget = 4 * time.Second
)

// clock is the injectable time source; Now readings carry a monotonic clock.
type clock interface {
	Now() time.Time
	// Sleep waits for d or until ctx ends, returning the context error.
	Sleep(ctx context.Context, d time.Duration) error
}

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }

func (systemClock) Sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
