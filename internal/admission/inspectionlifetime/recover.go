package inspectionlifetime

import (
	"context"
	"errors"
	"time"

	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	guardianrecovery "github.com/hishamkaram/delegation-layer/internal/guardian/recovery"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

// recoverInspectionLifetime is the sole inspection policy that turns an ended
// worker observation into lifetime termination authority. Only an operation
// with neither lifetime intent nor registration belongs to the historical path.
func RecoverInspectionLifetime(ctx context.Context, operation *inspectionop.Operation) (resultErr error) {
	if ctx == nil {
		return context.Canceled
	}
	if operation == nil {
		return task.ErrEvidenceFault
	}
	if _, err := guardianclosure.ReadAuxiliaryClosureProof(ctx, operation); err == nil {
		return nil
	} else if !errors.Is(err, guardianclosure.ErrProofPending) {
		return err
	}

	intent, err := guardianrecovery.OptionalIntent(operation.ReadLifetimeIntentContext(ctx))
	if err != nil {
		return err
	}
	registration, err := guardianrecovery.OptionalRegistration(operation.ReadLifetimeRegistrationContext(ctx))
	if err != nil {
		return err
	}
	if intent == nil && registration == nil {
		if _, fenceErr := operation.ReadLifetimeUnlaunchedContext(ctx); fenceErr == nil {
			return nil
		} else if !task.RecordAbsent(fenceErr) {
			return fenceErr
		}
		if operation.Request().Binding.WorkerExitProof == inspectioncontract.WorkerExitProofGuardianWaitV1 && operation.Expired(time.Now()) {
			_, fenceErr := operation.SealLifetimeUnlaunchedContext(ctx)
			return fenceErr
		}
		return nil
	}
	owner, err := operation.TryAcquireLifetimeOwner(ctx)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, owner.Release()) }()

	return ReconcileInspectionLifetimeOwned(ctx, operation)
}

// reconcileInspectionLifetimeOwned applies the inspection recovery policy
// while its caller retains the lifetime-owner lease. It is shared by external
// recovery and the live guardian's deterministic scope-collision path.
func ReconcileInspectionLifetimeOwned(ctx context.Context, operation *inspectionop.Operation) error {
	if operation == nil {
		return task.ErrEvidenceFault
	}
	return guardianrecovery.ReconcileRecordsOwned(ctx, operation)
}
