package dependency

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

// Classify classifies a missing or unreadable lifetime
// dependency as an identity mismatch. A failed durability proof is no
// statement about the dependency, so it keeps its own class.
func Classify(err error) error {
	if err == nil ||
		prooferr.DecisionIs(err, taskfault.ErrIdentityMismatch) ||
		prooferr.DecisionIs(err, task.ErrEvidenceFault) ||
		errors.Is(err, context.Canceled) ||
		errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return prooferr.Classify(taskfault.ErrIdentityMismatch, err)
}
