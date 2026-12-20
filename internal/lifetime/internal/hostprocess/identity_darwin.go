//go:build darwin

package hostprocess

import (
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/darwinproc"
)

// Live reports the start token of a live process.
func Live(pid int) (bool, string, error) {
	present, zombie, token, err := darwinproc.Reader(darwinproc.Native).Inspect(pid)
	if err != nil || !present || zombie {
		return present && !zombie, "", err
	}
	return true, token, nil
}

// Started accepts an unreaped zombie because cmd.Start
// succeeded and the caller still owns the single Wait. Until Wait reaps it,
// the PID cannot be reused and its start token remains stable launch evidence.
func Started(pid int) (bool, string, error) {
	present, identity, err := darwinproc.Reader(darwinproc.Native).Started(pid)
	if err != nil || !present {
		return present, "", err
	}
	return true, identity.StartToken, nil
}
