package record

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// ErrReportHandle refuses a write, or the Close of a borrowed view, on a
// handle that only describes its journal.
var ErrReportHandle = fmt.Errorf("%w: a workspace report handle cannot change or close its journal", task.ErrInvalidPermit)

// RequireActing refuses a record write through a passive journal.
func RequireActing(reading taskdir.ControlReading) error {
	if reading == taskdir.ObserveControlReads {
		return ErrReportHandle
	}
	return nil
}
