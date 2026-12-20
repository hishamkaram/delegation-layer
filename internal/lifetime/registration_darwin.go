//go:build darwin

package lifetime

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/pinref"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/scopeid"
	lifetimeplan "github.com/hishamkaram/delegation-layer/internal/lifetime/plan"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

func preparePlatformPlan(rootID, ownerKind, taskID string) (lifetimeplan.Plan, error) {
	return lifetimeplan.ProcessGroup(rootID, ownerKind, taskID), nil
}

func createPreparedPlatformScope(ctx context.Context, plan lifetimeplan.Plan) (*Scope, error) {
	ref, err := NewRef(plan.Kind(), plan.Assurance(), plan.Identifier())
	if err != nil {
		return nil, err
	}
	return openProcessGroupScope(ctx, ref)
}

func openPreparedPlatformScope(context.Context, lifetimeplan.Plan) (*Scope, error) {
	return nil, scopeerr.ErrScopeAbsent
}

func openRegisteredPlatformScope(ctx context.Context, plan lifetimeplan.Plan, ref Ref) (*Scope, error) {
	if ref.kind != plan.Kind() || ref.assurance != plan.Assurance() {
		return nil, scopeerr.ErrInvalidRef
	}
	identifier := ref.identifier
	if scopeid.ValidateGroup(identifier) != nil {
		var err error
		identifier, _, err = pinref.Decode(identifier)
		if err != nil {
			return nil, err
		}
	}
	if identifier != plan.Identifier() {
		return nil, scopeerr.ErrInvalidRef
	}
	return openProcessGroupScope(ctx, ref)
}
