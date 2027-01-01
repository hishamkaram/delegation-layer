package contract

import (
	"fmt"
	"io/fs"
)

// NotFoundError names a schedule or scheduled execution that this state root
// does not hold. It matches fs.ErrNotExist.
type NotFoundError struct {
	// Kind is the public name of the missing record.
	Kind string
	ID   string
}

// The records a schedule command looks up by ID.
const (
	ScheduleRecord  = "schedule"
	ExecutionRecord = "scheduled execution"
)

func (e *NotFoundError) Error() string {
	return fmt.Sprintf("This state root has no %s with ID %s. Run delegate schedule list --json to see the saved schedules.", e.Kind, e.ID)
}

func (*NotFoundError) Unwrap() error { return fs.ErrNotExist }
