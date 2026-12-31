package collectattempt

import (
	"context"
	"errors"

	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/interactionview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
)

func WithInteraction(ctx context.Context, td *taskdir.TaskDir, ref predicateref.PredicateRef, observed *projected.Observation) (*taskoutcome.OutcomeRecord, error) {
	outcome, collectErr := CollectAttemptContext(ctx, td, ref)
	interaction, provider, interactionErr := interactionview.ReadInteraction(td)
	if interaction != nil {
		observed.Interaction, observed.InteractionProvider = interaction, provider
	}
	if outcome != nil {
		return outcome, collectErr
	}
	return nil, errors.Join(collectErr, interactionErr)
}
