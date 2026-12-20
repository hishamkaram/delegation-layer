package releasewait

import (
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/collectionwait"
)

const AcquisitionLimit = 5 * time.Second

func RetainContention(err, prior, contextErr error) error {
	if prior != nil && contextErr != nil && prooferr.AllErrorCauses(err, func(cause error) bool {
		return errors.Is(cause, contextErr)
	}) {
		return errors.Join(prior, err)
	}
	return err
}

func Contended(err error) bool {
	// Reuse the whole-error policy; a joined I/O/cleanup/active-owner fault must
	// never become retry permission. A missing seal is not release contention.
	return prooferr.DecisionIs(err, task.ErrLockBusy) && !prooferr.DecisionIs(err, task.ErrNoSeal) && collectionwait.PendingOnly(err)
}
