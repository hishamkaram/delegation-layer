package commandclass

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// CallerInterrupted reports whether err records only that the caller's own
// context ended before the operation produced a result. Such an operation
// never ran against the supervisor, so it is evidence of neither binding drift
// nor unknown queue state. A pure context error while ctx is still live came
// from somewhere else and keeps its caller's fault attribution.
func CallerInterrupted(ctx context.Context, err error) bool {
	return ctx.Err() != nil && prooferr.ContextInterruptionOnly(err)
}
