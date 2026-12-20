package testsupport

import (
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"

	"golang.org/x/sys/unix"
)

type JoinedCleanupFault struct {
	faultfixture.BaseFaultInjector
	Name     string
	Cause    error
	Attempts int
}

func (*JoinedCleanupFault) OnLockFileBarrier(string) error      { return nil }
func (*JoinedCleanupFault) OnLockParentDirBarrier(string) error { return nil }
func (f *JoinedCleanupFault) OnFlock(path string, operation int) error {
	if filepath.Base(path) == f.Name && operation == unix.LOCK_UN {
		f.Attempts++
		return f.Cause
	}
	return nil
}
