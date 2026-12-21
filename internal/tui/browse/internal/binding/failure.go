package binding

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/history"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

// OpenFailure distinguishes an absent initial source from loss of a previously observed root.
func OpenFailure(err error, pinned bool) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if pinned {
		return errors.Join(history.ErrRootChanged, err)
	}
	if task.RecordAbsent(err) {
		return nil
	}
	return err
}
