package budget

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/execution/scopedcmd"
	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	projected "github.com/hishamkaram/delegation-layer/internal/inspection/contract/projection"
)

// Native commands retain their task's supervision. Projection may perform a
// network read, so unlimited execution supplies the existing finite auxiliary
// inspection bound without adding an execution timer to the parent task.
func ForProjection(ctx context.Context) (context.Context, context.CancelFunc) {
	if scopedcmd.IsUnlimitedExecutionContext(ctx) {
		return context.WithTimeout(ctx, contract.AdmissionTimeout)
	}
	return ctx, func() {}
}

func Require(ctx context.Context) error {
	if ctx == nil {
		return projected.ErrProjectionDeadline
	}
	if deadline, ok := ctx.Deadline(); !ok || deadline.IsZero() {
		return projected.ErrProjectionDeadline
	}
	return Err(ctx)
}

func Err(ctx context.Context) error {
	if ctx == nil {
		return projected.ErrProjectionDeadline
	}
	if err := ctx.Err(); err != nil {
		return errors.Join(projected.ErrProjectionCanceled, err)
	}
	return nil
}
