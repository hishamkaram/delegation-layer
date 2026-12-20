package taskcreation_test

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// readControlRecord reads one record of a control journal as a report: under
// its lease, observing, with no proof.
func readControlRecord(control *taskdir.ControlDir, name string, record any) error {
	return control.ReadWithLock(context.Background(), taskdir.ObserveControlReads, func(tx *taskdir.ControlTransaction) error {
		return tx.Read(name, record)
	})
}

// controlRecordNames lists a control journal's names as a report: under its
// lease, observing, with no proof.
func controlRecordNames(ctx context.Context, control *taskdir.ControlDir) (names []string, err error) {
	err = control.ReadWithLock(ctx, taskdir.ObserveControlReads, func(tx *taskdir.ControlTransaction) error {
		var listErr error
		names, listErr = tx.RecordNames()
		return listErr
	})
	return names, err
}
