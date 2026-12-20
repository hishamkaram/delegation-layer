package routingpin

import (
	"context"

	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Require(ctx context.Context, reader *taskdir.ReadOnlyStore, expected taskdir.RootPin) error {
	current, err := reader.PinRootContext(ctx)
	if err != nil {
		return err
	}
	if !current.Equal(expected) {
		return infraorigin.ErrIdentity
	}
	return nil
}
