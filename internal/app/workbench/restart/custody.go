package restart

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/dispatchcustody"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Required(cause error) bool {
	return prooferr.AnyErrorNode(cause, func(node error) bool {
		var admission *dispatchcustody.Error
		if errors.As(node, &admission) && admission.Pending() {
			return true
		}
		var owner interface{ RetainedStore() *taskdir.Store }
		if errors.As(node, &owner) && owner.RetainedStore() != nil {
			return true
		}
		var lifetime *taskdir.LifetimeOwnerCleanupError
		return errors.As(node, &lifetime) && lifetime != nil && lifetime.Lease() != nil && lifetime.Lease().CleanupPending()
	})
}
