package testsupport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// WaitForEmptySnapshot observes an already-born supervisor without lifecycle
// mutation. Each callback validates its exact resource/fence, reads a complete
// snapshot, and settles its attempt-owned client before returning. closeErr is
// only an independent completion/cleanup failure, never a copy of readErr.
// The caller owns the finite context; no deadline is replaced or extended.
func WaitForEmptySnapshot(ctx context.Context, observe func(context.Context) (snapshot pueue.QueueSnapshot, readErr, closeErr error)) (pueue.QueueSnapshot, error) {
	if ctx == nil || observe == nil {
		return pueue.QueueSnapshot{}, os.ErrInvalid
	}
	if _, finite := ctx.Deadline(); !finite {
		return pueue.QueueSnapshot{}, os.ErrInvalid
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	var last error
	for {
		if err := ctx.Err(); err != nil {
			return pueue.QueueSnapshot{}, errors.Join(last, err)
		}
		snapshot, readErr, closeErr := observe(ctx)
		if len(snapshot.Jobs) != 0 {
			return snapshot, errors.Join(readErr, closeErr, fmt.Errorf("supervisor fixture expected an empty snapshot, got %d jobs", len(snapshot.Jobs)))
		}
		if closeErr != nil || ctx.Err() != nil {
			return snapshot, errors.Join(last, readErr, closeErr, ctx.Err())
		}
		if readErr == nil || !completedTransientSnapshot(readErr) {
			return snapshot, readErr
		}
		last = readErr
		select {
		case <-ctx.Done():
			return snapshot, errors.Join(last, ctx.Err())
		case <-ticker.C:
		}
	}
}

func completedTransientSnapshot(err error) bool {
	if !errors.Is(err, pueue.ErrStatusTransient) || !errors.Is(err, pueue.ErrStatusOperational) || taskdir.CleanupFault(err) {
		return false
	}
	if task.AnyErrorNode(err, func(node error) bool {
		_, retained := node.(interface{ RetainsResidentCleanup() })
		return retained
	}) {
		return false
	}
	exits, unknown, eof := 0, 0, 0
	safe := task.AllErrorCauses(err, func(cause error) bool {
		var exited interface {
			ExitCode() int
			Exited() bool
		}
		switch {
		case errors.As(cause, &exited):
			exits++
			return exited.Exited() && exited.ExitCode() > 0
		case errors.Is(cause, pueue.ErrUnknown):
			unknown++
			return true
		case errors.Is(cause, io.EOF):
			eof++
			return true
		default:
			return errors.Is(cause, pueue.ErrStatusTransient) || errors.Is(cause, pueue.ErrStatusOperational)
		}
	})
	// Snapshot adds one ErrUnknown; an empty stream adds the canonical
	// ErrUnknown+EOF pair. Extra unknown/EOF siblings are independent faults.
	return safe && exits == 1 && eof <= 1 && unknown == eof+1
}
