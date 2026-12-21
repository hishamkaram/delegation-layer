//go:build darwin || linux

package pidvacancy

import (
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	"golang.org/x/sys/unix"
)

// Only the kernel's getpgid result is accepted here. A missing procfs entry
// can also mean a missing mount or a visibility restriction.
func vacant(pgid int, err error) (bool, error) {
	if errors.Is(err, unix.ESRCH) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("check worker PID occupancy: %w", err)
	}
	if pgid <= 0 {
		return false, scopeerr.ErrUnverifiableLaunch
	}
	return false, nil
}
