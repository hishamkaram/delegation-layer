package leasefixture

import (
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"

	"golang.org/x/sys/unix"
)

type Unlock struct {
	faultfixture.BaseFaultInjector
	Name       string
	Failure    error
	CountCalls bool
	calls      int
}

func (*Unlock) OnLockFileBarrier(string) error      { return nil }
func (*Unlock) OnLockParentDirBarrier(string) error { return nil }

func (f *Unlock) OnFlock(path string, operation int) error {
	if operation == unix.LOCK_UN && filepath.Base(path) == f.Name {
		if f.CountCalls {
			f.calls++
		}
		return f.Failure
	}
	return nil
}

func (f *Unlock) Calls() int { return f.calls }

var _ filelease.LockFaultInjector = (*Unlock)(nil)
