package lockfault

import (
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"golang.org/x/sys/unix"
)

type Unlock struct {
	faultfixture.BaseFaultInjector
	Path    string
	Failure error
	Fired   bool
}

func (f *Unlock) OnLockFileBarrier(string) error      { return nil }
func (f *Unlock) OnLockParentDirBarrier(string) error { return nil }
func (f *Unlock) OnFlock(path string, operation int) error {
	if path == f.Path && operation == unix.LOCK_UN && !f.Fired {
		f.Fired = true
		return f.Failure
	}
	return nil
}
