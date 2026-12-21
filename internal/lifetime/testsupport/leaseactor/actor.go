//go:build linux || darwin

package leaseactor

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/leasechild"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/leasewire"
	"golang.org/x/sys/unix"
)

func Run(t *testing.T, kill leasechild.Kill) {
	mode := os.Getenv(leasewire.Mode)
	if mode == "" {
		t.Skip("fixed native shutdown lease helper")
	}
	deadline, err := strconv.ParseInt(os.Getenv("DELEGATE_SHUTDOWN_LEASE_DEADLINE"), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithDeadline(t.Context(), time.Unix(0, deadline))
	defer cancel()
	if err = runShutdownLeaseFixture(ctx, mode, kill); err != nil {
		t.Fatal(err)
	}
}

func runShutdownLeaseFixture(ctx context.Context, mode string, kill leasechild.Kill) error {
	directory := os.Getenv("DELEGATE_SHUTDOWN_LEASE_DIRECTORY")
	switch mode {
	case "caller":
		return shutdownLeaseCaller(ctx, directory, kill)
	case "owner":
		return shutdownLeaseOwner(ctx, directory, kill)
	case "role":
		return shutdownLeaseRole(ctx, directory)
	case "driver-early", "driver-retained":
		return shutdownLeaseCleanupFixture(ctx, directory, mode)
	case "version-gate":
		ref, err := processwatch.ObserveProcess(os.Getpid())
		if err != nil {
			return err
		}
		if err = leasewire.WriteIdentity(directory, "version", ref); err != nil {
			return err
		}
		<-ctx.Done()
		return ctx.Err()
	default:
		return errors.New("unknown fixed shutdown lease fixture mode")
	}
}

func shutdownLeaseInherited() ([]*os.File, error) {
	files := make([]*os.File, 0, 7)
	for fd := 3; fd <= 9; fd++ {
		if _, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); err != nil {
			return files, err
		}
		unix.CloseOnExec(fd)
		if fd >= 8 {
			if err := unix.SetNonblock(fd, true); err != nil {
				return files, err
			}
		}
		files = append(files, os.NewFile(uintptr(fd), "shutdown-lease-inherited"))
	}
	return files, nil
}

func shutdownLeaseMayLaunch(ctx context.Context, directory string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := os.Stat(filepath.Join(directory, "abort"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return errors.Join(errors.New("native fixture launches closed"), err)
}

func shutdownLeaseCaller(ctx context.Context, directory string, kill leasechild.Kill) (resultErr error) {
	if err := shutdownLeaseMayLaunch(ctx, directory); err != nil {
		return err
	}
	files, err := shutdownLeaseInherited()
	defer func() { resultErr = errors.Join(resultErr, leasewire.CloseFiles(files)) }()
	if err != nil {
		return err
	}
	command, err := leasewire.Command(directory, "owner", os.Getenv("DELEGATE_SHUTDOWN_LEASE_ROLE"), os.Getenv("DELEGATE_SHUTDOWN_LEASE_BINARY"), leasewire.Deadline(ctx))
	if err != nil {
		return err
	}
	command.ExtraFiles = files
	child, err := kill.Start(command)
	if child == nil {
		return err
	}
	if err != nil {
		return errors.Join(err, leasechild.Finalize(ctx, child))
	}
	if err = leasewire.WriteIdentity(directory, "owner", child.Reference()); err != nil {
		return errors.Join(err, leasechild.Finalize(ctx, child))
	}
	// The direct child already has its single Wait. After handoff this caller
	// exits; the native adopter owns any later Wait, never the proof driver.
	if err = leasewire.WaitFile(ctx, directory, "cli.json"); err != nil {
		return errors.Join(err, leasechild.Finalize(ctx, child))
	}
	return nil
}

func shutdownLeaseOwner(ctx context.Context, directory string, kill leasechild.Kill) (resultErr error) {
	if err := shutdownLeaseMayLaunch(ctx, directory); err != nil {
		return err
	}
	files, err := shutdownLeaseInherited()
	defer func() { resultErr = errors.Join(resultErr, leasewire.CloseFiles(files)) }()
	if err != nil {
		return err
	}
	command, err := shutdownLeaseActuator(ctx, directory)
	if err != nil {
		return err
	}
	if os.Getenv("DELEGATE_SHUTDOWN_LEASE_ROLE") == "shutdown" {
		command.ExtraFiles = []*os.File{files[0]}
	}
	child, err := kill.Start(command)
	if child == nil {
		return err
	}
	if err != nil {
		return errors.Join(err, leasechild.Finalize(ctx, child))
	}
	if err = leasewire.WriteIdentity(directory, "cli", child.Reference()); err != nil {
		return errors.Join(err, leasechild.Finalize(ctx, child))
	}
	control := files[6]
	if err = control.SetReadDeadline(leasewire.Deadline(ctx)); err != nil {
		return errors.Join(err, leasechild.Finalize(ctx, child))
	}
	var instruction [1]byte
	_, readErr := control.Read(instruction[:])
	return errors.Join(readErr, leasechild.Finalize(ctx, child))
}

func shutdownLeaseActuator(ctx context.Context, directory string) (*exec.Cmd, error) {
	role, binary := os.Getenv("DELEGATE_SHUTDOWN_LEASE_ROLE"), os.Getenv("DELEGATE_SHUTDOWN_LEASE_BINARY")
	if role == "shutdown" || role == "status" || role == "log" || role == "edit" {
		arguments := []string{"-c", filepath.Join(directory, "config.json"), role}
		if role == "log" || role == "edit" {
			arguments = append(arguments, "1")
		}
		command := exec.Command(binary, arguments...)
		command.Env = []string{"HOME=" + directory, "PATH=/usr/bin:/bin", "LANG=C"}
		return command, nil
	}
	return leasewire.Command(directory, "role", role, binary, leasewire.Deadline(ctx))
}

func shutdownLeaseRole(ctx context.Context, directory string) (resultErr error) {
	connection, err := (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(directory, "s"))
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, connection.Close()) }()
	if err = connection.SetDeadline(leasewire.Deadline(ctx)); err != nil {
		return err
	}
	if err = leasewire.WriteFrame(connection, []byte(leasewire.Secret)); err != nil {
		return err
	}
	var release [1]byte
	_, err = connection.Read(release[:])
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}
