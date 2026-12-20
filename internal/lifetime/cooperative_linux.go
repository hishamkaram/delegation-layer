//go:build linux

package lifetime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"

	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/groupmatch"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/hostprocess"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/incarnation"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/procfs"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/procstat"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/scopeid"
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

func configureProcessGroupCommand(_ *processGroupScope, cmd *exec.Cmd) error {
	// A private session keeps the caller outside the cooperative ownership
	// closure and lets discovery retain descendants that create new groups or
	// sessions when delegated cgroups are unavailable.
	return lifetimesession.ConfigureIndependentSession(cmd)
}

func configureProcessGroupOwner() error {
	if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("configure Linux process-scope owner: %w", err)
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

func startedProcessGroupID(pid int) (int, error) { return processGroupID(pid) }

type linuxProcessHandle struct {
	pid int
	fd  int
}

type linuxPidfdOperations struct {
	open    func(int) (int, error)
	inspect func(int) (procstat.Record, bool, error)
	close   func(int) error
}

func nativeLinuxPidfdOperations() linuxPidfdOperations {
	return linuxPidfdOperations{
		open:    func(pid int) (int, error) { return unix.PidfdOpen(pid, 0) },
		inspect: procfs.LiveRecord,
		close:   unix.Close,
	}
}

func signalVerifiedProcessGroup(ctx context.Context, _ *processGroupScope, pgid int, refs []launchidentity.LaunchRef, signal syscall.Signal) (resultErr error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	handles, err := openVerifiedLinuxProcessHandles(pgid, refs, nativeLinuxPidfdOperations())
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, closeLinuxProcessHandles(handles, unix.Close)) }()
	if len(handles) == 0 {
		return errProcessNoSuchEntity
	}
	for _, handle := range handles {
		if err = ctx.Err(); err != nil {
			return err
		}
		if err = unix.PidfdSendSignal(handle.fd, unix.Signal(signal), nil, 0); err != nil && !errors.Is(err, unix.ESRCH) {
			return fmt.Errorf("signal PID %d through pidfd: %w", handle.pid, err)
		}
	}
	return nil
}

func validateProcessGroupReferenceIdentifier(identifier string) error {
	return scopeid.ValidateGroup(identifier)
}

func openProcessGroupPlatformState(ctx context.Context, ref Ref) (string, processGroupPin, error) {
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	return ref.identifier, nil, nil
}

func bindProcessGroupPlatformState(*processGroupScope) error { return nil }

func processGroupPlatformReference(scope *processGroupScope) Ref {
	return Ref{kind: lifetimebackend.KindProcessGroup, assurance: lifetimebackend.AssuranceCooperative, identifier: scope.identifier}
}

func validateProcessGroupLaunch(_ *processGroupScope, pid, pgid int) error {
	if pgid != pid {
		return fmt.Errorf("%w: PID %d is in PGID %d, want its own group", scopeerr.ErrUnverifiableLaunch, pid, pgid)
	}
	return nil
}

func validateProcessGroupSignalTargets(_ *processGroupScope, _ map[int][]launchidentity.LaunchRef) error {
	return nil
}

func processGroupPlatformInfrastructure(*processGroupScope) []processidentity.ProcessRef { return nil }

func releaseProcessGroupPlatformState(*processGroupScope) error { return nil }

func destroyProcessGroupPlatformState(*processGroupScope) error { return nil }

func openVerifiedLinuxProcessHandles(pgid int, refs []launchidentity.LaunchRef, operations linuxPidfdOperations) ([]linuxProcessHandle, error) {
	if len(refs) == 0 || operations.open == nil || operations.inspect == nil || operations.close == nil {
		return nil, fmt.Errorf("%w: no stable process-handle verifier for group %d", scopeerr.ErrUnverifiableLaunch, pgid)
	}
	handles := make([]linuxProcessHandle, 0, len(refs))
	seen := make(map[int]struct{}, len(refs))
	for _, ref := range refs {
		if err := launchidentity.Validate(ref); err != nil || ref.PGID() != pgid {
			return nil, errors.Join(
				fmt.Errorf("%w: launch reference does not belong to process group %d", scopeerr.ErrUnverifiableLaunch, pgid),
				closeLinuxProcessHandles(handles, operations.close),
			)
		}
		if _, exists := seen[ref.PID()]; exists {
			continue
		}
		handle, present, err := openVerifiedLinuxProcessHandle(pgid, ref, operations)
		if err != nil {
			return nil, errors.Join(err, closeLinuxProcessHandles(handles, operations.close))
		}
		if !present {
			continue
		}
		seen[ref.PID()] = struct{}{}
		handles = append(handles, handle)
	}
	return handles, nil
}

func openVerifiedLinuxProcessHandle(pgid int, ref launchidentity.LaunchRef, operations linuxPidfdOperations) (linuxProcessHandle, bool, error) {
	fd, err := operations.open(ref.PID())
	if procfs.Absent(err) {
		return linuxProcessHandle{}, false, nil
	}
	if err != nil {
		record, present, inspectErr := operations.inspect(ref.PID())
		if inspectErr == nil && (!present || record.StartToken != ref.StartToken() || record.PGID != pgid) {
			return linuxProcessHandle{}, false, nil
		}
		return linuxProcessHandle{}, false, fmt.Errorf("open pidfd for PID %d: %w", ref.PID(), err)
	}
	record, present, inspectErr := operations.inspect(ref.PID())
	if inspectErr == nil && present && record.StartToken == ref.StartToken() && record.PGID == pgid {
		return linuxProcessHandle{pid: ref.PID(), fd: fd}, true, nil
	}
	closeErr := operations.close(fd)
	if inspectErr != nil || closeErr != nil {
		return linuxProcessHandle{}, false, errors.Join(inspectErr, closeErr)
	}
	return linuxProcessHandle{}, false, nil
}

func processGroupMembersPresent(pgid int, refs []launchidentity.LaunchRef) (bool, error) {
	return groupmatch.Present(pgid, refs, hostprocess.Live, processGroupID, errProcessNoSuchEntity)
}

func closeLinuxProcessHandles(handles []linuxProcessHandle, closeHandle func(int) error) error {
	if closeHandle == nil {
		return fmt.Errorf("%w: pidfd closer is unavailable", scopeerr.ErrUnverifiableLaunch)
	}
	var resultErr error
	for _, handle := range handles {
		resultErr = errors.Join(resultErr, closeHandle(handle.fd))
	}
	return resultErr
}

func requireLinuxPidfd() error {
	fd, err := unix.PidfdOpen(os.Getpid(), 0)
	if err != nil {
		return fmt.Errorf("%w: Linux pidfd support is unavailable: %w", scopeerr.ErrUnsupported, err)
	}
	if err = unix.Close(fd); err != nil {
		return fmt.Errorf("close Linux pidfd capability probe: %w", err)
	}
	return nil
}

func rawProcessSignal(pid int, signal syscall.Signal) error {
	return unix.Kill(pid, signal)
}

func processGroupExists(pgid int) (bool, error) {
	err := rawProcessSignal(-pgid, 0)
	if err == nil || errors.Is(err, unix.EPERM) {
		return true, nil
	}
	if procfs.Absent(err) {
		return false, nil
	}
	return false, err
}

func abortOwnedChild(ctx context.Context, process *os.Process, ref processidentity.ProcessRef) error {
	return abortOwnedChildWith(ctx, process, ref, probeChildWaitable)
}

// probeChildWaitable makes the same waitid(P_PID, WEXITED|WNOWAIT) call Go's
// Wait uses to mark the child done before reaping it, without blocking or
// consuming its status. ECHILD means the child was already reaped.
func probeChildWaitable(pid int) error {
	var info unix.Siginfo
	for {
		err := unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOHANG|unix.WNOWAIT, nil)
		if !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}

func abortOwnedChildWith(ctx context.Context, process *os.Process, ref processidentity.ProcessRef, probeWaitable func(int) error) error {
	// Go orders a PID-mode Wait's reap after a concurrent signal only when
	// waitid works; where it returns ENOSYS, Wait reaps without that ordering
	// and a reused PID could receive the signal, so none is sent.
	switch err := probeWaitable(ref.PID()); {
	case errors.Is(err, unix.ECHILD):
		return nil
	case errors.Is(err, unix.ENOSYS):
		return fmt.Errorf("%w: waitid is unavailable, so child %d's reap cannot be ordered before a signal: %w", scopeerr.ErrUnsupported, ref.PID(), err)
	case err != nil:
		return fmt.Errorf("probe child %d before its signal: %w", ref.PID(), err)
	}
	present, zombie, token, err := procfs.Inspect(ref.PID())
	if err != nil {
		return err
	}
	if !present || zombie || !incarnation.Matches(token, ref.StartToken()) {
		return nil
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	// The identity check above can race the child's concurrent Wait, and the
	// start token has clock-tick resolution. The signal therefore goes through
	// the child's own handle: Go signals through the pidfd it opened at Start,
	// or, with waitid available as probed above, by PID only while its Wait
	// has not reaped the child, so a reused PID is never signalled.
	if err = process.Signal(unix.SIGKILL); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return fmt.Errorf("signal child %d: %w", ref.PID(), err)
	}
	return nil
}

func killUnwaitedChild(pid int) error {
	if err := unix.Kill(pid, unix.SIGKILL); err != nil && !errors.Is(err, unix.ESRCH) {
		return fmt.Errorf("kill unwaited child %d: %w", pid, err)
	}
	return nil
}
