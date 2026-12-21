package maintenanceeligibility

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// This is eligibility only. The existing transition and mutation owners
// recheck the canonical completion predicate under their own mutation leases.
func Check(ctx context.Context, root string, runtime supervisorref.SupervisorRef) (complete bool, resultErr error) {
	if !supervisorroot.IsPrivateConfig(root, runtime.ConfigPath) {
		// A validated recovery alias may observe its retained endpoint, but it
		// never grants maintenance authority over the published generation.
		return false, nil
	}
	resultErr = pueue.WithSupervisorLeaseContext(ctx, root, func(lockedContext context.Context) error {
		published, found, err := bindingrecord.Read(root)
		if err != nil {
			return err
		}
		// Optional installation maintenance needs the published pair. A
		// compatible observation client must not reopen that unavailable pair.
		if !found || published != runtime {
			return lockedContext.Err()
		}
		complete, err = generationhistory.Complete(root, published)
		return errors.Join(err, lockedContext.Err())
	})
	return complete, resultErr
}
