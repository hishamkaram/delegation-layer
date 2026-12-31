package maintenancestall

import (
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"golang.org/x/sys/unix"
)

// Lease holds the maintenance lease acquisition until the
// observation has ended, so the scan itself is the interrupted step. Release
// must close only after the scan's own derived context has ended; otherwise the
// scan can still finish.
type Lease struct {
	faultfixture.BaseFaultInjector
	Release <-chan struct{}
}

func (*Lease) OnLockFileBarrier(string) error      { return nil }
func (*Lease) OnLockParentDirBarrier(string) error { return nil }
func (s *Lease) OnFlock(path string, operation int) error {
	if strings.HasSuffix(path, ".maintenance.lock") && operation&unix.LOCK_UN == 0 {
		<-s.Release
	}
	return nil
}
