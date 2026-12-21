package containment

import (
	"context"
	"errors"
	"fmt"

	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

type FinalizationScope interface {
	Terminate(context.Context, []launchidentity.LaunchRef) error
	EmptyContext(context.Context, []launchidentity.LaunchRef) (bool, error)
}

// finalizeLifetimeScope is the sole terminate-and-prove-empty policy used by
// live guardians and recovery. A concurrent cleanup is accepted only after a
// fresh independent observation proves the scope empty.
func Finalize(ctx context.Context, scope FinalizationScope, refs []launchidentity.LaunchRef) error {
	if ctx == nil {
		return scopeerr.ErrNilContext
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	empty, err := ObserveEmpty(ctx, scope, refs)
	if err != nil {
		return fmt.Errorf("observe lifetime scope: %w", err)
	}
	if empty {
		return nil
	}
	if terminateErr := scope.Terminate(ctx, refs); terminateErr != nil {
		emptyAfterError, observeErr := ObserveEmpty(ctx, scope, refs)
		if observeErr == nil && emptyAfterError {
			return nil
		}
		return errors.Join(fmt.Errorf("terminate nonempty lifetime scope: %w", terminateErr), observeErr)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	empty, err = ObserveEmpty(ctx, scope, refs)
	if err != nil {
		return fmt.Errorf("reobserve lifetime scope: %w", err)
	}
	if !empty {
		return ErrScopeNotEmpty
	}
	return nil
}
