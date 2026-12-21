//go:build !linux && !darwin

package lifetime

import (
	"context"

	lifetimeplan "github.com/hishamkaram/delegation-layer/internal/lifetime/plan"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

func preparePlatformPlan(string, string, string) (lifetimeplan.Plan, error) {
	return lifetimeplan.Plan{}, scopeerr.ErrUnsupported
}

func createPreparedPlatformScope(context.Context, lifetimeplan.Plan) (*Scope, error) {
	return nil, scopeerr.ErrUnsupported
}

func openPreparedPlatformScope(context.Context, lifetimeplan.Plan) (*Scope, error) {
	return nil, scopeerr.ErrUnsupported
}

func openRegisteredPlatformScope(context.Context, lifetimeplan.Plan, Ref) (*Scope, error) {
	return nil, scopeerr.ErrUnsupported
}
