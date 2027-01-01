package recovery

import (
	"context"
	"errors"
	"fmt"
	"time"

	guardiancontainment "github.com/hishamkaram/delegation-layer/internal/guardian/containment"
	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

const lifetimeRecoveryTimeout = 10 * time.Second

// ErrRecoveryPending preserves a live guardian's exclusive finalization authority.
var ErrRecoveryPending = errors.New("task lifetime recovery is owned by an active guardian")

// RecoverTaskLifetime is the sole ordinary-task recovery policy. It runs only
// after the saved scheduler row has ended. A busy owner means the guardian is
// still completing its transition; an observer never competes with it.
func RecoverTaskLifetime(parent context.Context, td *taskdir.TaskDir) (resultErr error) {
	if parent == nil {
		return context.Canceled
	}
	if td == nil {
		return task.ErrEvidenceFault
	}
	intent, err := OptionalIntent(td.ReadLifetimeIntentContext(parent))
	if err != nil {
		return err
	}
	registration, err := OptionalRegistration(td.ReadLifetimeRegistrationContext(parent))
	if err != nil {
		return err
	}
	if intent == nil && registration == nil {
		return nil
	}
	owner, err := td.TryAcquireLifetimeOwnerContext(parent)
	if owner != nil {
		defer func() { resultErr = owner.ReleaseWithError(resultErr) }()
	}
	var cleanup *taskdir.LifetimeOwnerCleanupError
	if !errors.As(err, &cleanup) && errors.Is(err, task.ErrLockBusy) {
		return ErrRecoveryPending
	}
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(parent, lifetimeRecoveryTimeout)
	defer cancel()
	return nameOwnerLoss(td.TaskID, ReconcileTaskLifetimeOwned(ctx, td))
}

// ReconcileTaskLifetimeOwned applies the ordinary-task recovery policy while
// its caller retains the lifetime-owner lease. Live guardians use the same
// transition after a deterministic native-scope collision.
func ReconcileTaskLifetimeOwned(ctx context.Context, td *taskdir.TaskDir) error {
	if ctx == nil {
		return context.Canceled
	}
	if td == nil {
		return task.ErrEvidenceFault
	}
	return ReconcileRecordsOwned(ctx, td)
}

type lifetimeTerminationRecorder interface {
	RecordLifetimeTerminationContext(context.Context, string) (*lifetimerecord.LifetimeTerminationRecord, error)
}

func recordTaskLifetimeTerminationContext(ctx context.Context, recorder lifetimeTerminationRecorder, cause string) (*lifetimerecord.LifetimeTerminationRecord, error) {
	if ctx == nil {
		return nil, context.Canceled
	}
	return recorder.RecordLifetimeTerminationContext(ctx, cause)
}

func recoverLifetimeScope(ctx context.Context, scope guardiancontainment.FinalizationScope, refs []launchidentity.LaunchRef, assurance string) error {
	if assurance != lifetimerecord.LifetimeAssuranceExact {
		if len(refs) == 0 {
			return ownerLost(fmt.Errorf("%w: cooperative scope has no durable launch identity", scopeerr.ErrUnverifiableLaunch))
		}
		return ownerLost(errors.Join(
			scope.Terminate(ctx, refs),
			fmt.Errorf("%w: cooperative recovery has no live owner proof", scopeerr.ErrUnverifiableLaunch),
		))
	}
	return guardiancontainment.Finalize(ctx, scope, refs)
}
