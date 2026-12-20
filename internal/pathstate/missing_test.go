package pathstate_test

import (
	"errors"
	"io/fs"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pathstate"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestScheduleMissingClassifierKeepsJoinedFault(t *testing.T) {
	if !pathstate.OnlyMissing(errors.Join(fs.ErrNotExist, fs.ErrNotExist)) || pathstate.OnlyMissing(errors.Join(fs.ErrNotExist, task.ErrInvariantFault)) {
		t.Fatal("absence classifier discarded a joined fault")
	}
}
