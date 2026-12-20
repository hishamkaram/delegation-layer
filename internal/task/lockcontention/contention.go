package lockcontention

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// Only reports a nonempty error whose every leaf is lock contention.
// The caller must separately account for retained cleanup ownership.
func Only(err error) bool {
	return prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, task.ErrLockBusy) })
}
