//go:build darwin

package lifetime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/audittoken"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/darwinmarker"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/darwinproc"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/groupmatch"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/hostprocess"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/incarnation"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/ownership"
	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	lifetimesession "github.com/hishamkaram/delegation-layer/internal/lifetime/session"
	"golang.org/x/sys/unix"
)

var (
	processSignalTerm            = syscall.SIGTERM
	processSignalKill            = syscall.SIGKILL
	errProcessNoSuchEntity error = unix.ESRCH
)

const darwinProcInfoCallSignalAuditToken int32 = 0x11

const darwinProcessIdentityRefreshAttempts = 3

type darwinAuditSignal func(pid int, pidVersion int32, signal syscall.Signal) error

func configureProcessGroupOwner() error {
	return nil
}

func configureProcessGroupCommand(scope *processGroupScope, cmd *exec.Cmd) error {
	attr, err := validatedDarwinProcessAttributes(cmd)
	if err != nil {
		return err
	}
	if scope == nil || scope.pin == nil {
		// Each new provider launch owns a private session. Discovery retains the
		// marker and exact topology ledger so children that create nested sessions
		// remain discoverable without a helper process or numeric group authority.
		return lifetimesession.ConfigureIndependentSession(cmd)
	}
	return configurePinnedDarwinProcessGroupCommand(cmd, attr, scope.pin.processRef())
}

func validatedDarwinProcessAttributes(cmd *exec.Cmd) (syscall.SysProcAttr, error) {
	if cmd == nil {
		return syscall.SysProcAttr{}, fmt.Errorf("%w: nil command", scopeerr.ErrInvalidRef)
	}
	if cmd.Process != nil || cmd.ProcessState != nil {
		return syscall.SysProcAttr{}, fmt.Errorf("%w: command has already started", scopeerr.ErrConflictingSysProc)
	}
	attr := syscall.SysProcAttr{}
	if cmd.SysProcAttr != nil {
		attr = *cmd.SysProcAttr
		if attr.Setctty || attr.Foreground || attr.Ctty != 0 {
			return syscall.SysProcAttr{}, fmt.Errorf("%w: process-scope launch conflicts with terminal or PGID settings", scopeerr.ErrConflictingSysProc)
		}
	}
	return attr, nil
}

func configurePinnedDarwinProcessGroupCommand(cmd *exec.Cmd, attr syscall.SysProcAttr, pin processidentity.ProcessRef) error {
	if err := incarnation.Validate(pin.PID(), pin.StartToken()); err != nil {
		return err
	}
	if attr.Setsid {
		return fmt.Errorf("%w: legacy Darwin process-group pin conflicts with session settings", scopeerr.ErrConflictingSysProc)
	}
	if attr.Setpgid || attr.Pgid != 0 {
		if attr.Setpgid && attr.Pgid == pin.PID() {
			return nil
		}
		return fmt.Errorf("%w: process-scope launch conflicts with terminal or PGID settings", scopeerr.ErrConflictingSysProc)
	}
	if pin.PID() <= 1 {
		return fmt.Errorf("%w: invalid Darwin process-group pin", scopeerr.ErrUnverifiableLaunch)
	}
	// Existing pinned references retain their historical launch topology until
	// their immutable records drain.
	attr.Setpgid = true
	attr.Pgid = pin.PID()
	cmd.SysProcAttr = &attr
	return nil
}

func signalDarwinProcessWith(
	ctx context.Context,
	ref launchidentity.LaunchRef,
	signal syscall.Signal,
	observe func(int) (bool, darwinproc.Identity, error),
	send darwinAuditSignal,
) (bool, error) {
	if err := validateDarwinProcessSignalRequest(ctx, ref, signal, observe, send); err != nil {
		return false, err
	}
	for attempt := 0; attempt < darwinProcessIdentityRefreshAttempts; attempt++ {
		present, retry, err := signalDarwinProcessOnce(ctx, ref, signal, observe, send)
		if !retry {
			return present, err
		}
		// A Darwin exec can advance pidversion while preserving the stable
		// uniqueid. The next bounded pass re-reads it before retrying.
	}
	return false, errProcessNoSuchEntity
}

func validateDarwinProcessSignalRequest(
	ctx context.Context,
	ref launchidentity.LaunchRef,
	signal syscall.Signal,
	observe func(int) (bool, darwinproc.Identity, error),
	send darwinAuditSignal,
) error {
	if ctx == nil {
		return scopeerr.ErrNilContext
	}
	if err := launchidentity.Validate(ref); err != nil {
		return err
	}
	if signal != syscall.SIGTERM && signal != syscall.SIGKILL {
		return fmt.Errorf("%w: unsupported Darwin process signal %d", scopeerr.ErrInvalidRef, signal)
	}
	if observe == nil || send == nil {
		return fmt.Errorf("%w: Darwin audit-token signal path is unavailable", scopeerr.ErrUnverifiableLaunch)
	}
	return nil
}

func signalDarwinProcessOnce(
	ctx context.Context,
	ref launchidentity.LaunchRef,
	signal syscall.Signal,
	observe func(int) (bool, darwinproc.Identity, error),
	send darwinAuditSignal,
) (bool, bool, error) {
	if err := ctx.Err(); err != nil {
		return false, false, err
	}
	present, identity, err := observe(ref.PID())
	if errors.Is(err, unix.ESRCH) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	if !present || !incarnation.Matches(identity.StartToken, ref.StartToken()) {
		return false, false, nil
	}
	if err = send(ref.PID(), identity.PIDVersion, signal); err == nil {
		return true, false, nil
	}
	return false, errors.Is(err, unix.ESRCH), err
}

func signalDarwinProcess(pid int, pidVersion int32, signal syscall.Signal) error {
	token, err := audittoken.Encode(pid, pidVersion)
	if err != nil {
		return err
	}
	if signal != syscall.SIGTERM && signal != syscall.SIGKILL {
		return fmt.Errorf("%w: unsupported Darwin process signal %d", scopeerr.ErrInvalidRef, signal)
	}
	returned, err := darwinproc.Native(
		darwinProcInfoCallSignalAuditToken,
		0,
		uint32(signal),
		0,
		token,
	)
	if err != nil {
		return err
	}
	if returned != 0 {
		return fmt.Errorf("%w: Darwin audit-token signal returned %d", scopeerr.ErrUnverifiableLaunch, returned)
	}
	return nil
}

func processGroupID(pid int) (int, error) {
	pgid, err := unix.Getpgid(pid)
	if err != nil {
		return 0, err
	}
	return pgid, nil
}

func startedProcessGroupID(pid int) (int, error) {
	return darwinproc.StartedGroup(pid, processGroupID)
}

func signalProcessGroup(pgid int, signal syscall.Signal) error {
	return fmt.Errorf("%w: numeric Darwin process-group signaling is unavailable", scopeerr.ErrUnsupported)
}

func verifyLaunchIdentities(pgid int, refs []launchidentity.LaunchRef) error {
	return groupmatch.Verify(pgid, refs, hostprocess.Live, processGroupID)
}

func signalVerifiedProcessGroup(ctx context.Context, scope *processGroupScope, pgid int, refs []launchidentity.LaunchRef, signal syscall.Signal) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if scope != nil && scope.pin == nil {
		return signalDarwinProcessGroupWith(
			ctx,
			pgid,
			refs,
			signal,
			darwinproc.Reader(darwinproc.Native).Info,
			signalDarwinProcess,
		)
	}
	if err := verifyLaunchIdentities(pgid, refs); err != nil {
		return err
	}
	return signalDarwinPinnedProcessGroup(ctx, scope, pgid, signal)
}

func signalDarwinProcessGroupWith(
	ctx context.Context,
	pgid int,
	refs []launchidentity.LaunchRef,
	signal syscall.Signal,
	observe func(int) (bool, darwinproc.Identity, error),
	send darwinAuditSignal,
) error {
	if ctx == nil {
		return scopeerr.ErrNilContext
	}
	signaled := false
	for _, ref := range refs {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := launchidentity.Validate(ref); err != nil || ref.PGID() != pgid {
			return fmt.Errorf("%w: launch reference does not belong to process group %d", scopeerr.ErrUnverifiableLaunch, pgid)
		}
		present, err := signalDarwinProcessWith(ctx, ref, signal, observe, send)
		if err != nil {
			return err
		}
		signaled = signaled || present
	}
	if !signaled {
		return errProcessNoSuchEntity
	}
	return nil
}

func processGroupExists(pgid int) (bool, error) {
	err := unix.Kill(-pgid, 0)
	if err == nil || errors.Is(err, unix.EPERM) {
		return true, nil
	}
	if errors.Is(err, unix.ESRCH) {
		return false, nil
	}
	return false, err
}

func processGroupMembersPresent(pgid int, refs []launchidentity.LaunchRef) (bool, error) {
	return groupmatch.Present(pgid, refs, hostprocess.Live, processGroupID, errProcessNoSuchEntity)
}

func (s *processGroupScope) discoverProcessScopeLaunches(ctx context.Context, roots []launchidentity.LaunchRef, retained []launchidentity.LaunchRef, owner *processidentity.ProcessRef, anchors []processidentity.ProcessRef, pendingStart bool) ([]launchidentity.LaunchRef, error) {
	if ctx == nil {
		return nil, scopeerr.ErrNilContext
	}
	if len(roots) == 0 && len(retained) == 0 && !pendingStart {
		return nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	processes, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, fmt.Errorf("inspect Darwin process table: %w", err)
	}
	snapshots, err := snapshotDarwinProcessScope(ctx, s.identifier, processes, pendingStart)
	if err != nil {
		return nil, err
	}
	return ownership.DiscoverDarwin(roots, retained, owner, anchors, snapshots)
}

func snapshotDarwinProcessScope(
	ctx context.Context,
	identifier string,
	processes []unix.KinfoProc,
	pendingStart bool,
) ([]ownership.Snapshot, error) {
	snapshots := make([]ownership.Snapshot, 0, len(processes))
	effectiveUID := uint32(unix.Geteuid())
	for _, process := range processes {
		snapshot, include, err := snapshotDarwinProcess(ctx, identifier, process, effectiveUID, pendingStart)
		if err != nil {
			return nil, err
		}
		if !include {
			continue
		}
		snapshots = append(snapshots, snapshot)
	}
	return snapshots, nil
}

func snapshotDarwinProcess(
	ctx context.Context,
	identifier string,
	process unix.KinfoProc,
	effectiveUID uint32,
	pendingStart bool,
) (ownership.Snapshot, bool, error) {
	if err := ctx.Err(); err != nil {
		return ownership.Snapshot{}, false, err
	}
	pid := int(process.Proc.P_pid)
	if pid <= 1 || process.Proc.P_stat == 5 || process.Eproc.Ucred.Uid != effectiveUID {
		return ownership.Snapshot{}, false, nil
	}
	sessionID, err := unix.Getsid(pid)
	if errors.Is(err, unix.ESRCH) {
		return ownership.Snapshot{}, false, nil
	}
	if err != nil {
		return ownership.Snapshot{}, false, fmt.Errorf("inspect Darwin session for PID %d: %w", pid, err)
	}
	present, identity, err := darwinproc.Reader(darwinproc.Native).Census(pid, process)
	if err != nil {
		return ownership.Snapshot{}, false, fmt.Errorf("inspect Darwin identity for PID %d: %w", pid, err)
	}
	if !present {
		return ownership.Snapshot{}, false, nil
	}
	marked, err := darwinmarker.Observe(ctx, pid, identity.StartToken, identifier, pendingStart, darwinproc.Reader(darwinproc.Native).Inspect)
	if err != nil {
		return ownership.Snapshot{}, false, err
	}
	return ownership.Snapshot{
		PID:         pid,
		ParentPID:   int(process.Eproc.Ppid),
		PGID:        int(process.Eproc.Pgid),
		SessionID:   sessionID,
		StartToken:  identity.StartToken,
		ScopeMarked: marked,
		Zombie:      identity.Zombie,
	}, true, nil
}

func bindChild(process *os.Process, wait func() error) childOperations {
	pid := process.Pid
	return childOperations{wait: wait, abort: abortOwnedChild, kill: func() error { return killUnwaitedChild(pid) }}
}

func abortOwnedChild(ctx context.Context, ref processidentity.ProcessRef) error {
	// Process-group membership is irrelevant to the caller's own child; the
	// audit-token path verifies pid, pidversion and start identity in-kernel,
	// so a PID reused after a concurrent reap is never signalled. Go cannot
	// order its own handle's signal against Wait on Darwin.
	child, err := launchidentity.NewLaunchRef(ref.PID(), ref.StartToken(), 0)
	if err != nil {
		return err
	}
	_, err = signalDarwinProcessWith(ctx, child, syscall.SIGKILL, darwinproc.Reader(darwinproc.Native).Info, signalDarwinProcess)
	return err
}

func killUnwaitedChild(pid int) error {
	if err := unix.Kill(pid, unix.SIGKILL); err != nil && !errors.Is(err, unix.ESRCH) {
		return fmt.Errorf("kill unwaited child %d: %w", pid, err)
	}
	return nil
}
