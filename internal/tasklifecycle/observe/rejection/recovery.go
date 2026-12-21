package rejection

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// RejectedRecoveryAvailableContext is advisory. A failed or unavailable assessment
// never changes the original publication or starts provider work.
func RejectedRecoveryAvailableContext(ctx context.Context, td *taskdir.TaskDir, registry predicate.Registry, publication string, outcome *taskoutcome.OutcomeRecord, resultErr error) *bool {
	if publication != task.PublicationRejected.String() || outcome == nil || resultErr != nil {
		return nil
	}
	offer := false
	interpreter, err := registry.ResolveRecovery(outcome.Predicate)
	if err == nil && td != nil {
		available, availabilityErr := td.RecheckAvailableContext(ctx, interpreter)
		if availabilityErr == nil && available {
			offer = true
		}
	}
	return &offer
}
