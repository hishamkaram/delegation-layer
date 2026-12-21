package inspectionqueue

import (
	"context"
	"time"

	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
)

func DeadlineReached(ctx context.Context, operation *inspectionop.Operation) bool {
	return ctx.Err() != nil || operation.Expired(time.Now())
}
