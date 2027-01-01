package attach

import (
	"io/fs"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/attach/input"
)

// Only an absence of the task's own records is damaged evidence of the task.
func TestOnlyTheRecordsOfTheTaskCanBeDamaged(t *testing.T) {
	if !readFault(fs.ErrNotExist) {
		t.Error("a lost record is not a fault of the task")
	}
	for _, err := range []error{&EmitError{Cause: fs.ErrNotExist}, &input.ReadError{Cause: fs.ErrNotExist}, &StoppedError{Cause: fs.ErrNotExist}} {
		if readFault(err) {
			t.Errorf("%T is a fault of the task", err)
		}
	}
}
