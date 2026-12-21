package rootidentity

import (
	"context"

	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func RequirePin(ctx context.Context, store Observer, pin taskdir.RootPin) error {
	current, err := store.PinRootContext(ctx)
	if err != nil {
		return err
	}
	if !current.Equal(pin) {
		return infraorigin.ErrIdentity
	}
	return ctx.Err()
}
