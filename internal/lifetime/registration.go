package lifetime

import (
	"context"
	"errors"
	"fmt"
	"strings"

	lifetimeplan "github.com/hishamkaram/delegation-layer/internal/lifetime/plan"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

// Prepare selects and validates the strongest available backend without
// creating its native resource. ownerKind separates task and inspection
// namespaces for the same task ID.
func Prepare(rootID, ownerKind, taskID string) (lifetimeplan.Plan, error) {
	if err := validateCreateIDs(rootID, taskID); err != nil {
		return lifetimeplan.Plan{}, err
	}
	if ownerKind == "" || strings.TrimSpace(ownerKind) == "" || strings.ContainsRune(ownerKind, '\x00') {
		return lifetimeplan.Plan{}, fmt.Errorf("%w: owner kind is empty or contains NUL", scopeerr.ErrInvalidRef)
	}
	return preparePlatformPlan(rootID, ownerKind, taskID)
}

// CreatePrepared creates exactly the durable plan. It never selects a fallback
// backend after the plan has been persisted.
func CreatePrepared(plan lifetimeplan.Plan) (*Scope, error) {
	return CreatePreparedContext(context.Background(), plan)
}

// CreatePreparedContext retains cancellation through native creation and
// identity checks. Until return, this call owns cleanup of the empty scope.
func CreatePreparedContext(ctx context.Context, plan lifetimeplan.Plan) (*Scope, error) {
	if ctx == nil {
		return nil, scopeerr.ErrNilContext
	}
	if err := lifetimeplan.Validate(plan); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	scope, err := createPreparedPlatformScope(ctx, plan)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, errors.Join(err, scope.DestroyEmpty(), scope.Release())
	}
	return scope, nil
}

// OpenPrepared opens an existing resource at the exact planned location. It
// is used only to reconcile a crash between native creation and registration.
// Process-group plans have no persistent resource before a launch and report
// ErrScopeAbsent.
func OpenPrepared(plan lifetimeplan.Plan) (*Scope, error) {
	return OpenPreparedContext(context.Background(), plan)
}

// OpenPreparedContext retains recovery's cancellation while inspecting an
// existing resource. Cancellation releases handles without deleting that resource.
func OpenPreparedContext(ctx context.Context, plan lifetimeplan.Plan) (*Scope, error) {
	if ctx == nil {
		return nil, scopeerr.ErrNilContext
	}
	if err := lifetimeplan.Validate(plan); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	scope, err := openPreparedPlatformScope(ctx, plan)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, errors.Join(err, scope.Release())
	}
	return scope, nil
}

// OpenRegistered reopens a registered scope through its original durable
// plan. This allows recovery from a different caller cgroup while still
// proving the exact planned parent, child path, and created object identity.
func OpenRegistered(plan lifetimeplan.Plan, ref Ref) (*Scope, error) {
	return OpenRegisteredContext(context.Background(), plan, ref)
}

// OpenRegisteredContext reopens a registered scope while retaining the
// caller's cancellation and deadline through platform-specific identity
// checks.
func OpenRegisteredContext(ctx context.Context, plan lifetimeplan.Plan, ref Ref) (*Scope, error) {
	if ctx == nil {
		return nil, scopeerr.ErrNilContext
	}
	if err := lifetimeplan.Validate(plan); err != nil {
		return nil, err
	}
	if err := validateRefShape(ref); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return openRegisteredPlatformScope(ctx, plan, ref)
}
