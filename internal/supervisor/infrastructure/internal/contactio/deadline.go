package contactio

import (
	"context"
	"os"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
)

func Context(ctx context.Context, request ownerframe.OwnerRequest) (context.Context, context.CancelFunc, error) {
	if ctx == nil {
		return nil, nil, os.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if err := request.Validate(); err != nil {
		return nil, nil, err
	}
	deadline, err := infraprotocol.CanonicalStartupTime(request.Deadline)
	if err != nil {
		return nil, nil, err
	}
	if !time.Now().Before(deadline) {
		return nil, nil, context.DeadlineExceeded
	}
	operation, cancel := context.WithDeadline(ctx, deadline)
	if err = operation.Err(); err != nil {
		cancel()
		return nil, nil, err
	}
	return operation, cancel, nil
}

// Native socket deadline expiry may race the context timer's delivery.
func ContextError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if deadline, finite := ctx.Deadline(); finite && !time.Now().Before(deadline) {
		return context.DeadlineExceeded
	}
	return nil
}
