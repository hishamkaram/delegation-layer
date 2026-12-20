package inspectionlifetime

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectioncompletion"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/journalfault"
	guardianrecovery "github.com/hishamkaram/delegation-layer/internal/guardian/recovery"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
)

func TimelyCompletion(ctx context.Context, operation *inspectionop.Operation) (bool, error) {
	ready, err := completedInspectionEvidence(ctx, operation, true)
	return ready, journalfault.MarkRead(err)
}

func completedInspectionEvidence(ctx context.Context, operation *inspectionop.Operation, requireTermination bool) (bool, error) {
	result, completion, err := operation.ReadCompletedContext(ctx)
	if task.RecordAbsent(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var termination *lifetimerecord.LifetimeTerminationRecord
	if requireTermination {
		termination, err = operation.ReadLifetimeTerminationContext(ctx)
		if task.RecordAbsent(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
	if err = inspectioncompletion.Validate(operation.Deadline(), result, completion, termination, requireTermination); err != nil {
		return false, err
	}
	return true, nil
}

// successfulInspectionLifetimeEvidence validates durable lifetime proof only.
// Guardian-Wait workers always require empty-scope termination. A request
// saved without that immutable contract and without a lifetime journal keeps
// its historical queue-observation path.
func SuccessfulInspectionLifetimeEvidence(ctx context.Context, operation *inspectionop.Operation) (bool, error) {
	historical, err := HistoricalInspectionLifetime(ctx, operation)
	if err != nil {
		return false, err
	}
	return completedInspectionEvidence(ctx, operation, !historical)
}

func HistoricalInspectionLifetime(ctx context.Context, operation *inspectionop.Operation) (bool, error) {
	if ctx == nil {
		return false, context.Canceled
	}
	if operation == nil {
		return false, task.ErrEvidenceFault
	}
	intent, err := guardianrecovery.OptionalIntent(operation.ReadLifetimeIntentContext(ctx))
	if err != nil {
		return false, err
	}
	registration, err := guardianrecovery.OptionalRegistration(operation.ReadLifetimeRegistrationContext(ctx))
	if err != nil {
		return false, err
	}
	return inspectioncompletion.Historical(operation.Request().Binding, intent, registration), nil
}
