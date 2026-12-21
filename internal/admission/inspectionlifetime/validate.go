package inspectionlifetime

import (
	"context"
	"errors"
	"fmt"

	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func ValidateInspectionLifetime(ctx context.Context, operation *inspectionop.Operation, taskID string, job queuestatus.Job) error {
	if !job.Succeeded {
		historical, err := HistoricalInspectionLifetime(ctx, operation)
		if err != nil {
			return lifetimeValidationError(taskID, "lifetime termination is unproven", err)
		}
		if historical {
			return nil
		}
		if _, err = guardianclosure.ReadAuxiliaryClosureProof(ctx, operation); err != nil {
			return lifetimeValidationError(taskID, "lifetime termination is unproven", err)
		}
		return nil
	}
	ready, err := SuccessfulInspectionLifetimeEvidence(ctx, operation)
	if err != nil {
		return lifetimeValidationError(taskID, "lifetime evidence is invalid", err)
	}
	if !ready {
		return fmt.Errorf("%w: ended Delegate inspection %s is awaiting lifetime termination", grouprecord.ErrGroupMigrationBusy, taskID)
	}
	return nil
}

// lifetimeValidationError classifies evidence that could not be accepted. A
// failed durability proof is not invalid or unproven evidence: it is named
// as such, keeps its own recovery class and never acquires the
// migration-required sentinel.
func lifetimeValidationError(taskID, reason string, err error) error {
	if errors.Is(err, prooferr.ErrUncertainDurability) {
		return fmt.Errorf("ended Delegate inspection %s lifetime evidence durability is unproven: %w", taskID, err)
	}
	return prooferr.Classify(grouprecord.ErrGroupMigrationRequired, fmt.Errorf("ended Delegate inspection %s %s: %w", taskID, reason, err))
}
