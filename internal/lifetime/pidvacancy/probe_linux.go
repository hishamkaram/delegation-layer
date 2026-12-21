package pidvacancy

import (
	"fmt"

	"golang.org/x/sys/unix"
)

func probe(pid int) (bool, error) {
	if gone, err := vacant(unix.Getpgid(pid)); err != nil || gone {
		return gone, err
	}
	// Linux getpgid includes zombies. Inspect the child without consuming
	// status. ECHILD alone cannot exclude a live occupant of the same PID.
	var info unix.Siginfo
	if err := unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOWAIT|unix.WNOHANG, nil); err != nil {
		return false, fmt.Errorf("check worker exit without reaping: %w", err)
	}
	return terminal(info), nil
}

// Linux SIGCHLD si_code values from asm-generic/siginfo.h.
func terminal(info unix.Siginfo) bool {
	const (
		exited = 1
		killed = 2
		dumped = 3
	)
	if info.Signo != int32(unix.SIGCHLD) || info.Errno != 0 {
		return false
	}
	switch info.Code {
	case exited, killed, dumped:
		return true
	default:
		return false
	}
}
