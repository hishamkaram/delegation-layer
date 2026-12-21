package persisttime

import (
	"context"
	"time"
)

const Fallback = 5 * time.Second

// Bound makes persisttime the sole owner of local persistence timing.
// A finite caller deadline remains authoritative. Calls without one receive a
// bounded fallback so direct background use cannot wait forever. Cancellation
// bounds lock acquisition and pre-publication checks; once durable staging has
// started, its barriers and owned cleanup remain joined.
func Bound(ctx context.Context) (context.Context, context.CancelFunc, error) {
	if ctx == nil {
		return nil, nil, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if _, ok := ctx.Deadline(); ok {
		bounded, cancel := context.WithCancel(ctx)
		return bounded, cancel, nil
	}
	bounded, cancel := context.WithTimeout(ctx, Fallback)
	return bounded, cancel, nil
}

func Err(ctx context.Context) error {
	if ctx == nil {
		return context.Canceled
	}
	return ctx.Err()
}
