package containment

import (
	"context"
	"errors"
	"time"

	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

var ErrScopeNotEmpty = errors.New("task lifetime guardian: scope is not independently empty")

const releaseAttempts = 3

const DefaultCleanupTimeout = 5 * time.Second

func ObserveEmpty(ctx context.Context, scope FinalizationScope, refs []launchidentity.LaunchRef) (bool, error) {
	if ctx == nil {
		return false, scopeerr.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	return scope.EmptyContext(ctx, refs)
}

func Destroy(ctx context.Context, scope interface{ DestroyEmpty() error }) error {
	if ctx == nil {
		return scopeerr.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return scope.DestroyEmpty()
}

type lifetimeReleaseScope interface {
	Release() error
}

func Release(ctx context.Context, scope lifetimeReleaseScope) error {
	if ctx == nil {
		return scopeerr.ErrNilContext
	}
	if scope == nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var releaseErr error
	for attempt := 0; attempt < releaseAttempts; attempt++ {
		if err := scope.Release(); err == nil {
			return nil
		} else {
			releaseErr = errors.Join(releaseErr, err)
		}
		if err := ctx.Err(); err != nil {
			return errors.Join(releaseErr, err)
		}
	}
	return releaseErr
}

// ReleaseScopeUncanceled ignores caller cancellation but remains
// synchronous. A caller holding the lifetime-owner lease therefore retains it
// until the local scope handle has been released.
func ReleaseScopeUncanceled(parent context.Context, scope lifetimeReleaseScope) error {
	if parent == nil {
		return scopeerr.ErrNilContext
	}
	return Release(context.WithoutCancel(parent), scope)
}

func ObserveLaunch(ctx context.Context, scope interface {
	ObserveStarted(int) (launchidentity.LaunchRef, error)
}, pid int,
) (launchidentity.LaunchRef, error) {
	if ctx == nil {
		return launchidentity.LaunchRef{}, scopeerr.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return launchidentity.LaunchRef{}, err
	}
	ref, err := scope.ObserveStarted(pid)
	if err != nil {
		return launchidentity.LaunchRef{}, err
	}
	if err = ctx.Err(); err != nil {
		return launchidentity.LaunchRef{}, err
	}
	return ref, nil
}

func AppendLaunch(refs []launchidentity.LaunchRef, candidate launchidentity.LaunchRef) []launchidentity.LaunchRef {
	for _, existing := range refs {
		if existing.PID() == candidate.PID() && existing.StartToken() == candidate.StartToken() && existing.PGID() == candidate.PGID() {
			return refs
		}
	}
	return append(refs, candidate)
}
