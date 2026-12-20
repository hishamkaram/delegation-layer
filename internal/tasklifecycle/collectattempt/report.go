package collectattempt

import (
	"context"
	"errors"

	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func CollectAttempt(td *taskdir.TaskDir, predicate predicateref.PredicateRef) (*taskoutcome.OutcomeRecord, error) {
	return CollectAttemptContext(context.Background(), td, predicate)
}

// CollectAttemptContext publishes a sealed outcome or reports the one already
// published. Collection is a report of that winner: it issues no proof of it.
// An effect that rests on the winner, such as a session release or a
// scheduled result, proves it itself.
func CollectAttemptContext(ctx context.Context, td *taskdir.TaskDir, predicate predicateref.PredicateRef) (*taskoutcome.OutcomeRecord, error) {
	outcome, cleanupErr, collectErr := td.CollectReportContext(ctx, predicate)
	return outcome, errors.Join(cleanupErr, collectErr)
}
