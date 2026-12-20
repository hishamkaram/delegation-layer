package stoprpc

import (
	"context"
	"errors"
	"syscall"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/contactio"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func RequireInert(ctx context.Context, path string) error {
	connection, err := contactio.Dial(ctx, path)
	if err == nil {
		return prooferr.Classify(infraorigin.ErrIdentity, connection.Close())
	}
	if !prooferr.AllErrorCauses(err, func(cause error) bool {
		return task.RecordAbsent(cause) || errors.Is(cause, syscall.ECONNREFUSED)
	}) {
		return prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	return ctx.Err()
}
