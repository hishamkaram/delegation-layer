//go:build linux

package lifetime

import (
	"context"
	"errors"
	"fmt"
	"os"

	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/cgroupfs"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/cgroupref"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/scopeid"
	lifetimeplan "github.com/hishamkaram/delegation-layer/internal/lifetime/plan"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	"golang.org/x/sys/unix"
)

func preparePlatformPlan(rootID, ownerKind, taskID string) (lifetimeplan.Plan, error) {
	location, err := cgroupfs.Current()
	if err != nil {
		return processGroupFallback(rootID, ownerKind, taskID, err)
	}
	if controlErr := checkCgroupControls(location.CurrentPath()); controlErr != nil {
		return processGroupFallback(rootID, ownerKind, taskID, controlErr)
	}
	parent, err := openCgroupDirectory(location.CurrentPath())
	if err != nil {
		return processGroupFallback(rootID, ownerKind, taskID, err)
	}
	dev, ino, identityErr := cgroupIdentity(parent)
	closeErr := parent.Close()
	if identityErr != nil || closeErr != nil {
		return lifetimeplan.Plan{}, errors.Join(identityErr, closeErr)
	}
	name := scopeid.Cgroup(rootID, ownerKind, taskID)
	identifier := cgroupref.EncodePlan(location.CurrentPath(), dev, ino, name)
	return lifetimeplan.NewPlan(lifetimebackend.KindCgroupV2, lifetimebackend.AssuranceExact, identifier)
}

func processGroupFallback(rootID, ownerKind, taskID string, cgroupUnavailable error) (lifetimeplan.Plan, error) {
	if cgroupUnavailable == nil {
		return lifetimeplan.Plan{}, fmt.Errorf("%w: cgroup fallback has no cause", scopeerr.ErrInvalidRef)
	}
	if err := requireLinuxPidfd(); err != nil {
		return lifetimeplan.Plan{}, errors.Join(cgroupUnavailable, err)
	}
	return lifetimeplan.ProcessGroup(rootID, ownerKind, taskID), nil
}

func createPreparedPlatformScope(ctx context.Context, plan lifetimeplan.Plan) (*Scope, error) {
	if plan.Kind() == lifetimebackend.KindProcessGroup {
		if err := requireLinuxPidfd(); err != nil {
			return nil, err
		}
		ref, err := NewRef(plan.Kind(), plan.Assurance(), plan.Identifier())
		if err != nil {
			return nil, err
		}
		return openProcessGroupScope(ctx, ref)
	}
	locator, parent, err := openPlannedCgroupParent(ctx, plan)
	if err != nil {
		return nil, err
	}
	if contextErr := ctx.Err(); contextErr != nil {
		return nil, closePlannedCgroupParent(parent, contextErr)
	}
	if err = unix.Mkdirat(int(parent.Fd()), locator.Name(), 0o700); err != nil {
		if errors.Is(err, unix.EEXIST) {
			return nil, closePlannedCgroupParent(parent, fmt.Errorf("%w: planned cgroup already exists", scopeerr.ErrScopeExists))
		}
		return nil, closePlannedCgroupParent(parent, fmt.Errorf("create planned cgroup: %w", err))
	}
	if contextErr := ctx.Err(); contextErr != nil {
		return nil, closePlannedCgroupParent(parent, discardPreparedCgroup(parent, locator.Name(), nil, contextErr))
	}
	child, err := openCgroupDirectoryAt(parent, locator.Name())
	if err != nil {
		return nil, closePlannedCgroupParent(parent, discardPreparedCgroup(parent, locator.Name(), nil, err))
	}
	path := locator.Path()
	if controlErr := checkCgroupControlsAt(child); controlErr != nil {
		return nil, closePlannedCgroupParent(parent, discardPreparedCgroup(parent, locator.Name(), child, controlErr))
	}
	dev, ino, identityErr := cgroupIdentity(child)
	if identityErr != nil || ctx.Err() != nil {
		return nil, closePlannedCgroupParent(parent, discardPreparedCgroup(parent, locator.Name(), child, errors.Join(identityErr, ctx.Err())))
	}
	ref, refErr := NewRef(lifetimebackend.KindCgroupV2, lifetimebackend.AssuranceExact, cgroupref.Encode(path, dev, ino))
	if refErr != nil {
		return nil, closePlannedCgroupParent(parent, discardPreparedCgroup(parent, locator.Name(), child, refErr))
	}
	scope := newScope(ref, &cgroupScope{path: path, file: child})
	if closeErr := parent.Close(); closeErr != nil {
		return nil, errors.Join(
			fmt.Errorf("close planned cgroup parent: %w", closeErr),
			scope.DestroyEmpty(),
			scope.Release(),
		)
	}
	return scope, nil
}

func openPreparedPlatformScope(ctx context.Context, plan lifetimeplan.Plan) (*Scope, error) {
	if plan.Kind() == lifetimebackend.KindProcessGroup {
		return nil, scopeerr.ErrScopeAbsent
	}
	locator, parent, err := openPlannedCgroupParent(ctx, plan)
	if err != nil {
		return nil, err
	}
	child, err := openCgroupDirectoryAt(parent, locator.Name())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, unix.ENOENT) {
			return nil, closePlannedCgroupParent(parent, scopeerr.ErrScopeAbsent)
		}
		return nil, closePlannedCgroupParent(parent, fmt.Errorf("open planned cgroup: %w", err))
	}
	path := locator.Path()
	if controlErr := checkCgroupControlsAt(child); controlErr != nil {
		return nil, closePlannedCgroupParent(parent, errors.Join(fmt.Errorf("inspect planned cgroup controls: %w", controlErr), child.Close()))
	}
	dev, ino, identityErr := cgroupIdentity(child)
	if identityErr != nil {
		return nil, closePlannedCgroupParent(parent, errors.Join(identityErr, child.Close()))
	}
	ref, refErr := NewRef(lifetimebackend.KindCgroupV2, lifetimebackend.AssuranceExact, cgroupref.Encode(path, dev, ino))
	if refErr != nil {
		return nil, closePlannedCgroupParent(parent, errors.Join(refErr, child.Close()))
	}
	scope := newScope(ref, &cgroupScope{path: path, file: child})
	if closeErr := parent.Close(); closeErr != nil {
		return nil, errors.Join(fmt.Errorf("close planned cgroup parent: %w", closeErr), scope.Release())
	}
	return scope, nil
}

func openRegisteredPlatformScope(ctx context.Context, plan lifetimeplan.Plan, ref Ref) (*Scope, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if plan.Kind() == lifetimebackend.KindProcessGroup {
		return openRegisteredProcessGroupScope(ctx, plan, ref)
	}
	return openRegisteredCgroupScope(ctx, plan, ref)
}

func openRegisteredProcessGroupScope(ctx context.Context, plan lifetimeplan.Plan, ref Ref) (*Scope, error) {
	if ref.kind != plan.Kind() || ref.assurance != plan.Assurance() || ref.identifier != plan.Identifier() {
		return nil, scopeerr.ErrInvalidRef
	}
	if err := requireLinuxPidfd(); err != nil {
		return nil, err
	}
	return openProcessGroupScope(ctx, ref)
}

func openRegisteredCgroupScope(ctx context.Context, plan lifetimeplan.Plan, ref Ref) (*Scope, error) {
	if ref.kind != lifetimebackend.KindCgroupV2 || ref.assurance != lifetimebackend.AssuranceExact {
		return nil, scopeerr.ErrInvalidRef
	}
	locator, parent, err := openPlannedCgroupParent(ctx, plan)
	if err != nil {
		return nil, err
	}
	path, wantDev, wantIno, err := cgroupref.Decode(ref.identifier)
	if err != nil || path != locator.Path() {
		return nil, closePlannedCgroupParent(parent, errors.Join(scopeerr.ErrInvalidRef, err))
	}
	child, err := openRegisteredCgroupChild(ctx, parent, locator, path, wantDev, wantIno)
	if err != nil {
		return nil, closePlannedCgroupParent(parent, err)
	}
	scope := newScope(ref, &cgroupScope{path: path, file: child})
	if closeErr := parent.Close(); closeErr != nil {
		return nil, errors.Join(fmt.Errorf("close registered cgroup parent: %w", closeErr), scope.Release())
	}
	return scope, nil
}

func openRegisteredCgroupChild(ctx context.Context, parent *os.File, locator cgroupref.Locator, path string, wantDev, wantIno uint64) (*os.File, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	child, err := openCgroupDirectoryAt(parent, locator.Name())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, unix.ENOENT) {
			return nil, scopeerr.ErrScopeAbsent
		}
		return nil, fmt.Errorf("open registered cgroup: %w", err)
	}
	dev, ino, identityErr := cgroupIdentity(child)
	if identityErr != nil || dev != wantDev || ino != wantIno {
		return nil, errors.Join(fmt.Errorf("%w: registered cgroup identity changed", scopeerr.ErrInvalidRef), identityErr, child.Close())
	}
	if controlErr := checkCgroupControlsAt(child); controlErr != nil {
		return nil, errors.Join(fmt.Errorf("registered cgroup controls: %w", controlErr), child.Close())
	}
	if contextErr := ctx.Err(); contextErr != nil {
		return nil, errors.Join(contextErr, child.Close())
	}
	return child, nil
}

func openPlannedCgroupParent(ctx context.Context, plan lifetimeplan.Plan) (cgroupref.Locator, *os.File, error) {
	if contextErr := ctx.Err(); contextErr != nil {
		return cgroupref.Locator{}, nil, contextErr
	}
	locator, err := cgroupref.DecodePlan(plan.Identifier())
	if err != nil {
		return cgroupref.Locator{}, nil, err
	}
	location, err := cgroupfs.Current()
	if err != nil {
		return cgroupref.Locator{}, nil, fmt.Errorf("discover cgroup mount for plan: %w", err)
	}
	if err = cgroupref.ValidateParent(location.MountPath(), locator); err != nil {
		return cgroupref.Locator{}, nil, fmt.Errorf("%w: planned parent is outside cgroup mount", scopeerr.ErrInvalidRef)
	}
	if contextErr := ctx.Err(); contextErr != nil {
		return cgroupref.Locator{}, nil, contextErr
	}
	parent, err := openCgroupDirectory(locator.Parent())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cgroupref.Locator{}, nil, scopeerr.ErrScopeAbsent
		}
		return cgroupref.Locator{}, nil, fmt.Errorf("open planned cgroup parent: %w", err)
	}
	dev, ino, identityErr := cgroupIdentity(parent)
	if identityErr != nil || !locator.Matches(dev, ino) {
		return cgroupref.Locator{}, nil, errors.Join(fmt.Errorf("%w: planned cgroup parent identity changed", scopeerr.ErrInvalidRef), identityErr, parent.Close())
	}
	if contextErr := ctx.Err(); contextErr != nil {
		return cgroupref.Locator{}, nil, closePlannedCgroupParent(parent, contextErr)
	}
	return locator, parent, nil
}

func openCgroupDirectoryAt(parent *os.File, name string) (*os.File, error) {
	fd, err := unix.Openat(int(parent.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), name)
	if file == nil {
		return nil, errors.Join(errors.New("create planned cgroup file handle"), unix.Close(fd))
	}
	return file, nil
}

func discardPreparedCgroup(parent *os.File, name string, child *os.File, cause error) error {
	var closeErr error
	if child != nil {
		closeErr = child.Close()
	}
	removeErr := unix.Unlinkat(int(parent.Fd()), name, unix.AT_REMOVEDIR)
	return errors.Join(cause, closeErr, removeErr)
}

func closePlannedCgroupParent(parent *os.File, cause error) error {
	return errors.Join(cause, parent.Close())
}
