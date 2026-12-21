package receipts

import (
	"context"
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Current reports whether the exact receipt is published.
// A caller that skips the repair on the answer proves the receipt durable
// first. The receipt is later the only evidence that rows already rewritten to
// this runner may be rewritten again (RecordedPaths), and a
// skipped repair never republishes it: a receipt a crash removed after a skip
// would leave those rows unrepairable by the next runner. A report of the
// current supervisor observes the receipt and syncs nothing. A failed proof
// returns no positive answer.
func Current(ctx context.Context, store *taskdir.Store, name string, want Record, reading taskdir.ControlReading) (current bool, resultErr error) {
	if store == nil {
		return false, task.ErrInvalidPermit
	}
	if err := validate(store.Root, want); err != nil {
		return false, err
	}
	directory, err := store.OpenRunnerRepairContext(ctx, false)
	if task.RecordAbsent(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer func() { resultErr = errors.Join(resultErr, directory.Close()) }()
	return taskdir.ControlValue(func(fn func(*taskdir.ControlTransaction) error) error {
		return directory.ReadWithLock(ctx, reading, fn)
	}, func(tx *taskdir.ControlTransaction) (bool, error) {
		var got Record
		if readErr := tx.Read(name, &got); prooferr.DecisionIs(readErr, os.ErrNotExist) {
			return false, nil
		} else if readErr != nil {
			return false, readErr
		}
		if shapeErr := validate(store.Root, got); shapeErr != nil {
			return false, shapeErr
		}
		if got != want {
			return false, tx.Refuse(task.ErrEvidenceFault)
		}
		return true, nil
	})
}

func Publish(ctx context.Context, store *taskdir.Store, name string, receipt Record) (resultErr error) {
	if store == nil {
		return task.ErrInvalidPermit
	}
	if err := validate(store.Root, receipt); err != nil {
		return err
	}
	directory, err := store.OpenRunnerRepairContext(ctx, true)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, directory.Close()) }()
	_, err = directory.PutContext(ctx, name, receipt)
	return err
}
