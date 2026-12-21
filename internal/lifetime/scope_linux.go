//go:build linux

package lifetime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/cgroupfs"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/cgroupevents"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/cgroupref"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/hostprocess"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/scopepoll"
	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	"golang.org/x/sys/unix"
)

const (
	cgroupEventsName = "cgroup.events"
	cgroupKillName   = "cgroup.kill"
)

type cgroupScope struct {
	path string
	file *os.File
}

func openPlatformScope(ctx context.Context, ref Ref) (*Scope, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch ref.kind {
	case lifetimebackend.KindCgroupV2:
		return openCgroupScope(ref)
	case lifetimebackend.KindProcessGroup:
		if err := requireLinuxPidfd(); err != nil {
			return nil, err
		}
		return openProcessGroupScope(ctx, ref)
	default:
		return nil, fmt.Errorf("%w: unknown scope kind %q", scopeerr.ErrInvalidRef, ref.kind)
	}
}

func openCgroupScope(ref Ref) (*Scope, error) {
	path, wantDev, wantIno, err := cgroupref.Decode(ref.identifier)
	if err != nil {
		return nil, err
	}
	location, err := cgroupfs.Current()
	if err != nil {
		return nil, fmt.Errorf("%w: discover current cgroup: %w", scopeerr.ErrInvalidRef, err)
	}
	if path == location.CurrentPath() || !cgroupfs.Within(location.CurrentPath(), path) || !cgroupfs.Within(location.MountPath(), path) {
		return nil, fmt.Errorf("%w: cgroup reference is outside the current delegated subtree", scopeerr.ErrInvalidRef)
	}
	file, err := openCgroupDirectory(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w: cgroup scope %q: %w", scopeerr.ErrScopeAbsent, path, err)
		}
		return nil, fmt.Errorf("%w: open cgroup scope: %w", scopeerr.ErrInvalidRef, err)
	}
	dev, ino, identityErr := cgroupIdentity(file)
	if identityErr != nil {
		closeErr := file.Close()
		return nil, errors.Join(fmt.Errorf("%w: inspect cgroup identity: %w", scopeerr.ErrInvalidRef, identityErr), closeErr)
	}
	if dev != wantDev || ino != wantIno {
		closeErr := file.Close()
		return nil, errors.Join(fmt.Errorf("%w: cgroup identity changed", scopeerr.ErrInvalidRef), closeErr)
	}
	if controlErr := checkCgroupControlsAt(file); controlErr != nil {
		closeErr := file.Close()
		return nil, errors.Join(fmt.Errorf("%w: cgroup controls are unavailable: %w", scopeerr.ErrInvalidRef, controlErr), closeErr)
	}
	return newScope(ref, &cgroupScope{path: path, file: file}), nil
}

func (s *cgroupScope) configure(cmd *exec.Cmd) error {
	if cmd == nil {
		return fmt.Errorf("%w: nil command", scopeerr.ErrInvalidRef)
	}
	if cmd.Process != nil || cmd.ProcessState != nil {
		return fmt.Errorf("%w: command has already started", scopeerr.ErrConflictingSysProc)
	}
	fd := int(s.file.Fd())
	attr := syscall.SysProcAttr{}
	if cmd.SysProcAttr != nil {
		attr = *cmd.SysProcAttr
		if attr.UseCgroupFD || attr.CgroupFD != 0 {
			if attr.UseCgroupFD && attr.CgroupFD == fd {
				return nil
			}
			return fmt.Errorf("%w: command already has cgroup containment", scopeerr.ErrConflictingSysProc)
		}
	}
	attr.UseCgroupFD = true
	attr.CgroupFD = fd
	cmd.SysProcAttr = &attr
	return nil
}

func (s *cgroupScope) observeStarted(pid int) (launchidentity.LaunchRef, error) {
	present, token, err := hostprocess.Started(pid)
	if err != nil {
		return launchidentity.LaunchRef{}, fmt.Errorf("observe cgroup launch identity: %w", err)
	}
	if !present {
		return launchidentity.LaunchRef{}, fmt.Errorf("%w: process %d is absent", scopeerr.ErrUnverifiableLaunch, pid)
	}
	memberPath, err := cgroupfs.ProcessPath(pid)
	if err != nil {
		return launchidentity.LaunchRef{}, fmt.Errorf("observe cgroup membership for PID %d: %w", pid, err)
	}
	if !cgroupfs.Within(s.path, memberPath) {
		return launchidentity.LaunchRef{}, fmt.Errorf("%w: PID %d is outside cgroup scope", scopeerr.ErrUnverifiableLaunch, pid)
	}
	return launchidentity.NewLaunchRef(pid, token, 0)
}

func (s *cgroupScope) terminate(ctx context.Context, launchRefs []launchidentity.LaunchRef) error {
	if err := validateCgroupLaunchRefs(launchRefs); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := writeCgroupKillAt(s.file); err != nil {
		return fmt.Errorf("terminate cgroup scope: %w", err)
	}
	if err := scopepoll.UntilEmpty(ctx, scopepoll.Interval, func() (bool, error) {
		return cgroupEmptyAt(s.file)
	}, scopepoll.Sleep); err != nil {
		return fmt.Errorf("wait for cgroup scope to empty: %w", err)
	}
	return nil
}

func (s *cgroupScope) empty(launchRefs []launchidentity.LaunchRef) (bool, error) {
	if err := validateCgroupLaunchRefs(launchRefs); err != nil {
		return false, err
	}
	return cgroupEmptyAt(s.file)
}

func (s *cgroupScope) release() error {
	return s.file.Close()
}

func (s *cgroupScope) destroyEmpty() error {
	empty, err := s.empty(nil)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if !empty {
		return scopeerr.ErrNotEmpty
	}
	if err := os.Remove(s.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove empty cgroup scope: %w", err)
	}
	return nil
}

func validateCgroupLaunchRefs(refs []launchidentity.LaunchRef) error {
	for _, ref := range refs {
		if err := launchidentity.Validate(ref); err != nil || ref.PGID() != 0 {
			return fmt.Errorf("%w: cgroup launch reference is invalid", scopeerr.ErrInvalidLaunchRef)
		}
	}
	return nil
}

func openCgroupDirectory(path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), path)
	if file == nil {
		closeErr := unix.Close(fd)
		return nil, errors.Join(errors.New("create cgroup file handle"), closeErr)
	}
	return file, nil
}

func cgroupIdentity(file *os.File) (uint64, uint64, error) {
	var stat unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &stat); err != nil {
		return 0, 0, err
	}
	return uint64(stat.Dev), uint64(stat.Ino), nil
}

func checkCgroupControls(path string) error {
	directory, err := openCgroupDirectory(path)
	if err != nil {
		return err
	}
	return errors.Join(checkCgroupControlsAt(directory), directory.Close())
}

func cgroupEmpty(path string) (bool, error) {
	directory, err := openCgroupDirectory(path)
	if err != nil {
		return false, err
	}
	empty, emptyErr := cgroupEmptyAt(directory)
	return empty, errors.Join(emptyErr, directory.Close())
}

func checkCgroupControlsAt(directory *os.File) error {
	events, err := readCgroupControlAt(directory, cgroupEventsName)
	if err != nil {
		return err
	}
	if _, parseErr := cgroupevents.Empty(events); parseErr != nil {
		return parseErr
	}
	kill, err := openCgroupControlAt(directory, cgroupKillName, unix.O_WRONLY)
	if err != nil {
		return err
	}
	return kill.Close()
}

func writeCgroupKillAt(directory *os.File) error {
	kill, err := openCgroupControlAt(directory, cgroupKillName, unix.O_WRONLY)
	if err != nil {
		return err
	}
	_, writeErr := io.WriteString(kill, "1")
	return errors.Join(writeErr, kill.Close())
}

func cgroupEmptyAt(directory *os.File) (bool, error) {
	data, err := readCgroupControlAt(directory, cgroupEventsName)
	if err != nil {
		return false, err
	}
	return cgroupevents.Empty(data)
}

func readCgroupControlAt(directory *os.File, name string) ([]byte, error) {
	control, err := openCgroupControlAt(directory, name, unix.O_RDONLY)
	if err != nil {
		return nil, err
	}
	data, readErr := io.ReadAll(control)
	return data, errors.Join(readErr, control.Close())
}

func openCgroupControlAt(directory *os.File, name string, flags int) (*os.File, error) {
	if directory == nil || filepath.Base(name) != name || name == "." || name == "" {
		return nil, scopeerr.ErrInvalidRef
	}
	fd, err := unix.Openat(int(directory.Fd()), name, flags|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), name)
	if file == nil {
		return nil, errors.Join(errors.New("create cgroup control handle"), unix.Close(fd))
	}
	return file, nil
}
