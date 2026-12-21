package queue

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/commandstatus"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// WaitForEmptySnapshot observes an already-born supervisor without lifecycle
// mutation. Each callback validates its exact resource/fence, reads a complete
// snapshot, and settles its attempt-owned client before returning. closeErr is
// only an independent completion/cleanup failure, never a copy of readErr.
// The caller owns the finite context; no deadline is replaced or extended.
func WaitForEmptySnapshot(ctx context.Context, observe func(context.Context) (snapshot queuestatus.QueueSnapshot, readErr, closeErr error)) (queuestatus.QueueSnapshot, error) {
	if ctx == nil || observe == nil {
		return queuestatus.QueueSnapshot{}, os.ErrInvalid
	}
	if _, finite := ctx.Deadline(); !finite {
		return queuestatus.QueueSnapshot{}, os.ErrInvalid
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	var last error
	for {
		if err := ctx.Err(); err != nil {
			return queuestatus.QueueSnapshot{}, errors.Join(last, err)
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
	if !errors.Is(err, commandstatus.ErrStatusTransient) || !errors.Is(err, commandstatus.ErrStatusOperational) || taskdir.CleanupFault(err) {
		return false
	}
	if prooferr.AnyErrorNode(err, func(node error) bool {
		_, retained := node.(interface{ RetainsResidentCleanup() })
		return retained
	}) {
		return false
	}
	exits, unknown, eof := 0, 0, 0
	safe := prooferr.AllErrorCauses(err, func(cause error) bool {
		var exited interface {
			ExitCode() int
			Exited() bool
		}
		switch {
		case errors.As(cause, &exited):
			exits++
			return exited.Exited() && exited.ExitCode() > 0
		case errors.Is(cause, queueprotocol.ErrUnknown):
			unknown++
			return true
		case errors.Is(cause, io.EOF):
			eof++
			return true
		default:
			return errors.Is(cause, commandstatus.ErrStatusTransient) || errors.Is(cause, commandstatus.ErrStatusOperational)
		}
	})
	// Snapshot adds one ErrUnknown; an empty stream adds the canonical
	// ErrUnknown+EOF pair. Extra unknown/EOF siblings are independent faults.
	return safe && exits == 1 && eof <= 1 && unknown == eof+1
}
