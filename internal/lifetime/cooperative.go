package lifetime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"

	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/census"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/hostprocess"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/incarnation"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/launchset"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/scopepoll"
	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeenv"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

type processGroupScope struct {
	identifier        string
	ownership         launchset.Ledger
	owner             processidentity.ProcessRef
	ownerBound        bool
	directWaitPending bool
	anchors           []processidentity.ProcessRef
	pin               processGroupPin
}

// SetDirectWaitPending is for a dedicated one-command owner that also
// waits for its own child. A subreaper cannot distinguish that child from
// an adopted one by parent PID. Reserve before Start, including the gap
// before ObserveStarted, and clear only after Wait or a failed Start.
// A subsequent Terminate sweeps adopted zombies before the owner exits.
func (s *Scope) SetDirectWaitPending(pending bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if group, ok := s.impl.(*processGroupScope); ok {
		group.directWaitPending = pending
	}
}

// processGroupPin is compatibility infrastructure for the pre-session Darwin
// references. New scopes use per-process stable identities and do not carry a
// pin through this field.
type processGroupPin interface {
	processRef() processidentity.ProcessRef
}

func openProcessGroupScope(ctx context.Context, ref Ref) (*Scope, error) {
	if ctx == nil {
		return nil, scopeerr.ErrNilContext
	}
	if err := validateProcessGroupIdentifier(ref); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	identifier, pin, err := openProcessGroupPlatformState(ctx, ref)
	if err != nil {
		return nil, err
	}
	return newScope(ref, &processGroupScope{
		identifier: identifier,
		pin:        pin,
	}), nil
}

func (s *processGroupScope) bindOwnerProcess() error {
	if s == nil {
		return scopeerr.ErrClosed
	}
	if err := configureProcessGroupOwner(); err != nil {
		return err
	}
	ref, err := processwatch.ObserveProcess(os.Getpid())
	if err != nil {
		return fmt.Errorf("observe process-scope owner: %w", err)
	}
	if s.ownerBound {
		if s.owner.PID() == ref.PID() && incarnation.Matches(s.owner.StartToken(), ref.StartToken()) {
			return nil
		}
		return fmt.Errorf("%w: process-scope owner changed", scopeerr.ErrUnverifiableLaunch)
	}
	s.owner = ref
	s.ownerBound = true
	return bindProcessGroupPlatformState(s)
}

func (s *processGroupScope) trackOwnerProcess(ref processidentity.ProcessRef) error {
	if s == nil {
		return scopeerr.ErrClosed
	}
	if !s.ownerBound {
		return fmt.Errorf("%w: process-scope owner is not bound", scopeerr.ErrUnverifiableLaunch)
	}
	if err := incarnation.Validate(ref.PID(), ref.StartToken()); err != nil {
		return err
	}
	for _, existing := range s.anchors {
		if existing.PID() == ref.PID() && incarnation.Matches(existing.StartToken(), ref.StartToken()) {
			return nil
		}
	}
	s.anchors = append(s.anchors, ref)
	return nil
}

func validateProcessGroupIdentifier(ref Ref) error {
	if ref.kind != lifetimebackend.KindProcessGroup || ref.assurance != lifetimebackend.AssuranceCooperative {
		return fmt.Errorf("%w: process-group reference has the wrong type", scopeerr.ErrInvalidRef)
	}
	return validateProcessGroupReferenceIdentifier(ref.identifier)
}

func (s *processGroupScope) configure(cmd *exec.Cmd) error {
	if err := configureProcessGroupCommand(s, cmd); err != nil {
		return err
	}
	return scopeenv.Configure(cmd, s.identifier)
}

func (s *processGroupScope) observeStarted(pid int) (launchidentity.LaunchRef, error) {
	present, token, err := hostprocess.Started(pid)
	if err != nil {
		return launchidentity.LaunchRef{}, fmt.Errorf("observe process-group launch identity: %w", err)
	}
	if !present {
		return launchidentity.LaunchRef{}, fmt.Errorf("%w: process %d is absent", scopeerr.ErrUnverifiableLaunch, pid)
	}
	pgid, err := startedProcessGroupID(pid)
	if err != nil {
		return launchidentity.LaunchRef{}, fmt.Errorf("observe process-group membership for PID %d: %w", pid, err)
	}
	if err = validateProcessGroupLaunch(s, pid, pgid); err != nil {
		return launchidentity.LaunchRef{}, err
	}
	if targetErr := validateSignalTarget(pgid); targetErr != nil {
		return launchidentity.LaunchRef{}, targetErr
	}
	launchRef, err := launchidentity.NewLaunchRef(pid, token, pgid)
	if err != nil {
		return launchidentity.LaunchRef{}, err
	}
	s.ownership.Register(launchRef)
	return launchRef, nil
}

func (s *processGroupScope) terminate(ctx context.Context, launchRefs []launchidentity.LaunchRef) (resultErr error) {
	if !s.ownerBound {
		defer func() { resultErr = errors.Join(resultErr, processScopeOwnerUnavailable()) }()
	}
	operationCtx, cancel := context.WithTimeout(ctx, processGroupTerminationLimit)
	defer cancel()
	for {
		refs, err := s.refreshLaunchRefs(operationCtx, launchRefs)
		if err != nil {
			return err
		}
		groupRefs, err := launchset.Group(refs, validateSignalTarget)
		if err != nil {
			return err
		}
		if err = validateProcessGroupSignalTargets(s, groupRefs); err != nil {
			return err
		}
		for _, pgid := range launchset.SortedGroupIDs(groupRefs) {
			if terminateErr := terminateProcessGroup(operationCtx, s, pgid, groupRefs[pgid]); terminateErr != nil {
				return fmt.Errorf("terminate process group %d: %w", pgid, terminateErr)
			}
		}
		empty, err := s.proveEmptyContext(operationCtx, launchRefs, false)
		if err != nil {
			return err
		}
		if empty {
			return nil
		}
		if err = operationCtx.Err(); err != nil {
			return err
		}
	}
}

func (s *processGroupScope) empty(launchRefs []launchidentity.LaunchRef) (bool, error) {
	return s.emptyContext(context.Background(), launchRefs)
}

func (s *processGroupScope) emptyContext(ctx context.Context, launchRefs []launchidentity.LaunchRef) (bool, error) {
	empty, err := s.proveEmptyContext(ctx, launchRefs, false)
	if err != nil {
		return false, err
	}
	if !s.ownerBound {
		return false, processScopeOwnerUnavailable()
	}
	return empty, nil
}

func (s *processGroupScope) pendingStartEmpty(ctx context.Context) (bool, error) {
	if !s.ownerBound {
		return false, processScopeOwnerUnavailable()
	}
	return s.proveEmptyContext(ctx, nil, true)
}

func (s *processGroupScope) observeEmptyContext(ctx context.Context, launchRefs []launchidentity.LaunchRef, pendingStart bool) (bool, error) {
	if ctx == nil {
		return false, scopeerr.ErrNilContext
	}
	refs, err := s.refreshLaunchRefsWithMode(ctx, launchRefs, pendingStart)
	if err != nil {
		return false, err
	}
	groupRefs, err := launchset.Group(refs, validateSignalTarget)
	if err != nil {
		return false, err
	}
	for _, pgid := range launchset.SortedGroupIDs(groupRefs) {
		exists, err := processGroupMembersPresent(pgid, groupRefs[pgid])
		if err != nil {
			return false, fmt.Errorf("observe process group %d: %w", pgid, err)
		}
		if exists {
			return false, nil
		}
	}
	return true, nil
}

func (s *processGroupScope) proveEmptyContext(ctx context.Context, launchRefs []launchidentity.LaunchRef, pendingStart bool) (bool, error) {
	if !s.ownerBound {
		return s.observeEmptyContext(ctx, launchRefs, pendingStart)
	}
	return census.RequireConsecutiveEmpty(ctx, func(observationCtx context.Context) (bool, error) {
		return s.observeEmptyContext(observationCtx, launchRefs, pendingStart)
	})
}

func processScopeOwnerUnavailable() error {
	return fmt.Errorf("%w: process-scope owner is not bound", scopeerr.ErrUnverifiableLaunch)
}

func (s *processGroupScope) release() error {
	return releaseProcessGroupPlatformState(s)
}

func (s *processGroupScope) destroyEmpty() error {
	return destroyProcessGroupPlatformState(s)
}

func (s *processGroupScope) reference() Ref {
	return processGroupPlatformReference(s)
}

func (s *processGroupScope) refreshLaunchRefs(ctx context.Context, launchRefs []launchidentity.LaunchRef) ([]launchidentity.LaunchRef, error) {
	return s.refreshLaunchRefsWithMode(ctx, launchRefs, false)
}

func (s *processGroupScope) refreshLaunchRefsWithMode(ctx context.Context, launchRefs []launchidentity.LaunchRef, pendingStart bool) ([]launchidentity.LaunchRef, error) {
	roots := s.ownership.Roots(launchRefs)
	retained := s.ownership.RetainedRefs()
	var owner *processidentity.ProcessRef
	if s.ownerBound {
		ownerRef := s.owner
		owner = &ownerRef
	}
	anchors := append([]processidentity.ProcessRef(nil), s.anchors...)
	anchors = append(anchors, processGroupPlatformInfrastructure(s)...)
	discovered, err := s.discoverProcessScopeLaunches(ctx, roots, retained, owner, anchors, pendingStart)
	if err != nil {
		return nil, err
	}
	for _, ref := range discovered {
		if err = launchidentity.Validate(ref); err != nil || ref.PGID() <= 1 {
			return nil, fmt.Errorf("%w: discovered process-scope launch reference is invalid", scopeerr.ErrInvalidLaunchRef)
		}
		if err = validateSignalTarget(ref.PGID()); err != nil {
			return nil, err
		}
	}
	for _, root := range roots {
		s.ownership.Register(root)
	}
	s.ownership.ReplaceRetained(discovered, roots)
	return s.ownership.Merge(launchRefs), nil
}

func terminateProcessGroup(ctx context.Context, scope *processGroupScope, pgid int, refs []launchidentity.LaunchRef) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	exists, err := processGroupMembersPresent(pgid, refs)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	absent, err := sendVerifiedProcessGroupSignal(ctx, scope, pgid, refs, processSignalTerm, "TERM")
	if err != nil || absent {
		return err
	}
	empty, err := waitForProcessGroupGrace(ctx, pgid, refs)
	if err != nil || empty {
		return err
	}
	absent, err = sendVerifiedProcessGroupSignal(ctx, scope, pgid, refs, processSignalKill, "KILL")
	if err != nil || absent {
		return err
	}
	_, err = waitForProcessGroupGrace(ctx, pgid, refs)
	if err == nil {
		return nil
	}
	return fmt.Errorf("wait for process-group absence: %w", err)
}

func sendVerifiedProcessGroupSignal(ctx context.Context, scope *processGroupScope, pgid int, refs []launchidentity.LaunchRef, signal syscall.Signal, name string) (bool, error) {
	err := signalVerifiedProcessGroup(ctx, scope, pgid, refs, signal)
	if err == nil {
		return false, nil
	}
	if errors.Is(err, errProcessNoSuchEntity) {
		return true, requireAbsentProcessGroup(pgid, refs)
	}
	return false, fmt.Errorf("send %s: %w", name, err)
}

func waitForProcessGroupGrace(ctx context.Context, pgid int, refs []launchidentity.LaunchRef) (bool, error) {
	graceCtx, cancel := context.WithTimeout(ctx, processGroupTermGrace)
	err := scopepoll.UntilEmpty(graceCtx, scopepoll.Interval, func() (bool, error) {
		return processGroupEmpty(pgid, refs)
	}, scopepoll.Sleep)
	cancel()
	if err == nil {
		return true, nil
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		return false, err
	}
	// The outer scope loop takes a fresh census before another signal pass.
	// This catches children created between the previous census and the exact
	// member signals without allowing one numeric group to consume the entire
	// cleanup deadline.
	return processGroupEmpty(pgid, refs)
}

func processGroupEmpty(pgid int, refs []launchidentity.LaunchRef) (bool, error) {
	exists, err := processGroupMembersPresent(pgid, refs)
	return !exists, err
}

func requireAbsentProcessGroup(pgid int, refs []launchidentity.LaunchRef) error {
	empty, err := processGroupEmpty(pgid, refs)
	if err != nil {
		return err
	}
	if !empty {
		return fmt.Errorf("%w: process group %d remains present", scopeerr.ErrUnverifiableLaunch, pgid)
	}
	return nil
}

func validateSignalTarget(pgid int) error {
	if pgid <= 1 {
		return fmt.Errorf("%w: unsafe process-group ID %d", scopeerr.ErrInvalidLaunchRef, pgid)
	}
	current, err := processGroupID(os.Getpid())
	if err != nil {
		return fmt.Errorf("observe caller process group: %w", err)
	}
	if current == pgid {
		return fmt.Errorf("%w: target is the caller's process group", scopeerr.ErrInvalidLaunchRef)
	}
	return nil
}
