//go:build linux

package hostprocess

import (
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/procfs"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/procstat"
)

// Live reports the start token of a live process.
func Live(pid int) (bool, string, error) {
	return procstat.Live(procfs.Inspect(pid))
}

// Started accepts an unreaped zombie because cmd.Start
// succeeded and the caller still owns the single Wait. Until Wait reaps it,
// the PID cannot be reused and its start token remains stable launch evidence.
func Started(pid int) (bool, string, error) {
	present, _, token, err := procfs.Inspect(pid)
	if err != nil || !present {
		return present, "", err
	}
	return true, token, nil
}
