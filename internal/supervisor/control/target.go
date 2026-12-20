package control

import (
	"context"
	"os"

	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func CheckInfrastructureTarget(ctx context.Context, target *taskdir.Store, expected taskdir.RootPin) error {
	if target == nil {
		return os.ErrInvalid
	}
	current, err := target.PinRootContext(ctx)
	if err != nil {
		return err
	}
	if !current.Equal(expected) {
		return infraorigin.ErrIdentity
	}
	return nil
}
