//go:build darwin

package processid

import (
	"fmt"
	"strconv"

	"golang.org/x/sys/unix"
)

const darwinZombieProcessState = 5

func ObserveNative(pid int) (Observation, error) {
	processes, err := unix.SysctlKinfoProcSlice("kern.proc.pid", pid)
	if err != nil {
		return Observation{}, fmt.Errorf("inspect private supervisor process identity: %w", err)
	}
	if len(processes) == 0 {
		return Observation{}, nil
	}
	if len(processes) != 1 || processes[0].Proc.P_pid != int32(pid) {
		return Observation{}, fmt.Errorf("private supervisor process identity is ambiguous")
	}
	process := processes[0].Proc
	if process.P_stat == darwinZombieProcessState {
		return Observation{}, nil
	}
	start := process.P_starttime
	token := "darwin:" + strconv.FormatInt(start.Sec, 10) + ":" + strconv.FormatInt(int64(start.Usec), 10)
	return Observation{Present: true, StartToken: token}, nil
}
