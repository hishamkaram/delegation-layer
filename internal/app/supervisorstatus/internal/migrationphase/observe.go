package migrationphase

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
)

// The migration owner retains all replay authority. Status only reads its
// canonical phase facts under a shared bootstrap lease that excludes writers.
func Pending(ctx context.Context, root string) (bool, error) {
	if ctx == nil {
		return false, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	var resumePending bool
	err := pueue.WithSupervisorLeaseContext(ctx, root, func(context.Context) error {
		pending, pendingErr := generationhistory.Pending(root)
		if pendingErr != nil || !pending {
			return pendingErr
		}
		retargetable, readErr := pueue.PrivateMigrationRetargetableWithLock(root)
		resumePending = readErr == nil && !retargetable
		return readErr
	})
	return resumePending && err == nil, err
}
