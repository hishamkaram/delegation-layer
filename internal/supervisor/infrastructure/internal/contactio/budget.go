package contactio

import (
	"context"
	"time"
)

const (
	FrameReadTimeout = 5 * time.Second
	busyWriteTimeout = time.Second
)

func BusyDeadline(ctx context.Context) time.Time {
	deadline := time.Now().Add(busyWriteTimeout)
	if original, finite := ctx.Deadline(); finite && original.Before(deadline) {
		deadline = original
	}
	return deadline
}
