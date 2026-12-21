package journalfault

import (
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// Every refuses and counts every barrier of its store, lock
// initialization included.
type Every struct {
	faultfixture.BaseFaultInjector
	failure  error
	barriers int
}

func (f *Every) refuse() error {
	f.barriers++
	return f.failure
}

func (f *Every) OnDirBarrier(string) error           { return f.refuse() }
func (f *Every) OnParentDirBarrier(string) error     { return f.refuse() }
func (f *Every) OnPostLinkDirBarrier(string) error   { return f.refuse() }
func (f *Every) OnLockFileBarrier(string) error      { return f.refuse() }
func (f *Every) OnLockParentDirBarrier(string) error { return f.refuse() }
func (f *Every) OnFlock(string, int) error           { return nil }

func NewEvery(failure error) *Every { return &Every{failure: failure} }
func (f *Every) Barriers() int      { return f.barriers }
func (f *Every) Failure() error     { return f.failure }
