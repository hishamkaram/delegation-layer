package inspectionreplay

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
