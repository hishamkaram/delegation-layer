package contextread

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupread"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Passive(ctx context.Context, store *taskdir.ReadOnlyStore, reference infralaunch.LaunchContextReference) (record infralaunch.LaunchContext, resultErr error) {
	resultErr = startupread.WithPassiveRecords(ctx, store, func(_ startupread.OwnerReader, pin taskdir.RootPin) error {
		var err error
		record, err = ReadContextRecords(ctx, passiveContextReader{store}, reference, pin)
		return err
	})
	return record, resultErr
}
