//go:build linux || darwin

package leasewire

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"github.com/hishamkaram/delegation-layer/internal/testutil/raceenv"
)

const (
	Mode   = "DELEGATE_SHUTDOWN_LEASE_FIXTURE"
	Secret = "owned-shutdown-lease-gate"
)

func Command(directory, mode, role, binary string, deadline time.Time) (*exec.Cmd, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	command := exec.Command(executable, "-test.run=^TestShutdownLeaseFixture$", hanglimit.ChildTimeout)
	command.Dir = directory
	command.Env = raceenv.Prepare([]string{
		"HOME=" + directory, "PATH=/usr/bin:/bin", Mode + "=" + mode,
		"DELEGATE_SHUTDOWN_LEASE_DIRECTORY=" + directory, "DELEGATE_SHUTDOWN_LEASE_ROLE=" + role,
		"DELEGATE_SHUTDOWN_LEASE_BINARY=" + binary, "DELEGATE_SHUTDOWN_LEASE_DEADLINE=" + strconv.FormatInt(deadline.UnixNano(), 10),
	})
	return command, nil
}

func Deadline(ctx context.Context) time.Time {
	deadline, _ := ctx.Deadline()
	return deadline
}

func CloseFiles(files []*os.File) (resultErr error) {
	for _, file := range files {
		if file != nil {
			resultErr = errors.Join(resultErr, file.Close())
		}
	}
	return resultErr
}
