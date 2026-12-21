// Package record applies canonical reading and proof-scoped refusals to workspace records.
package record

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// ReadValue runs read in one transaction of control under reading and
// returns its value only when the transaction, its final proof included,
// succeeded: an unproven record never escapes beside ErrUncertainDurability.
// Typed conflicts stay in the error for the caller to classify.
func ReadValue[T any](ctx context.Context, control *taskdir.ControlDir, reading taskdir.ControlReading, read func(*taskdir.ControlTransaction) (T, error)) (T, error) {
	return taskdir.ControlValue(func(fn func(*taskdir.ControlTransaction) error) error {
		return control.ReadWithLock(ctx, reading, fn)
	}, read)
}

// LockedValue is ReadValue for an acting transaction that may also write.
func LockedValue[T any](ctx context.Context, control *taskdir.ControlDir, read func(*taskdir.ControlTransaction) (T, error)) (T, error) {
	return taskdir.ControlValue(func(fn func(*taskdir.ControlTransaction) error) error {
		return control.WithLock(ctx, fn)
	}, read)
}

func ClassifyRead(err error) error {
	if err == nil || task.RecordAbsent(err) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || prooferr.DecisionIs(err, taskfault.ErrIdentityMismatch) || prooferr.DecisionIs(err, task.ErrEvidenceFault) {
		return err
	}
	return prooferr.Classify(task.ErrEvidenceFault, err)
}

func ClassifyStored(err error) error {
	if err == nil || task.RecordAbsent(err) || prooferr.DecisionIs(err, task.ErrEvidenceFault) {
		return err
	}
	return prooferr.Classify(task.ErrEvidenceFault, err)
}

// Require classifies a failed read of a record that tx's
// earlier reads require. Its absence is a verdict on those reads, returned
// only once tx proves them; any other read failure keeps its own cause.
func Require(tx *taskdir.ControlTransaction, err error) error {
	if task.RecordAbsent(err) {
		return tx.Refuse(absentRequiredRecord(err))
	}
	return ClassifyRead(err)
}

// absentRequiredRecord labels the absence of a required record as an
// evidence fault.
func absentRequiredRecord(err error) error {
	return prooferr.Classify(task.ErrEvidenceFault, err)
}

// Refuse classifies err, a validation verdict on a record tx
// already read, and returns it only once those reads are proven: a failed
// proof is returned alone. Pass only such a verdict; read, I/O and proof
// errors are returned as they are.
func Refuse(tx *taskdir.ControlTransaction, err error) error {
	if err == nil {
		return nil
	}
	return tx.Refuse(ClassifyStored(err))
}
