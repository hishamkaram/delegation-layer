package lifetimefault

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
)

func Validation(err error) error {
	// A failed proof or unavailable record cannot establish a binding mismatch.
	if err == nil || recordfault.IOFailed(err) ||
		errors.Is(err, prooferr.ErrUncertainDurability) ||
		prooferr.DecisionIs(err, taskfault.ErrIdentityMismatch) ||
		prooferr.DecisionIs(err, task.ErrEvidenceFault) ||
		errors.Is(err, context.Canceled) ||
		errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return prooferr.Classify(taskfault.ErrIdentityMismatch, err)
}

// An absent dependency invalidates the completion. An unreadable one
// leaves its binding unknown and preserves the native fault.
func Completion(err error) error {
	if prooferr.ContextInterruptionOnly(err) || errors.Is(err, prooferr.ErrUncertainDurability) || recordfault.IOFailed(err) {
		return err
	}
	return prooferr.Classify(task.ErrEvidenceFault, Validation(err))
}

// ControlRead labels a failed lifetime record read. Absence,
// closure and interruption pass through; any other failure is an evidence
// fault.
func ControlRead(name string, err error) error {
	if task.RecordAbsent(err) || errors.Is(err, os.ErrClosed) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("invalid persisted %s: %w", name, err))
}
