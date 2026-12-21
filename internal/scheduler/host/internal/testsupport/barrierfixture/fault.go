package barrierfixture

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// All refuses and counts every barrier of its reader, lock
// initialization included. It has every lock hook so those are consulted.
type All struct {
	faultfixture.BaseFaultInjector
	barriers int
}

func (f *All) refuse() error {
	f.barriers++
	return errors.New("injected barrier failure")
}

func (f *All) OnDirBarrier(string) error           { return f.refuse() }
func (f *All) OnParentDirBarrier(string) error     { return f.refuse() }
func (f *All) OnPostLinkDirBarrier(string) error   { return f.refuse() }
func (f *All) OnLockFileBarrier(string) error      { return f.refuse() }
func (f *All) OnLockParentDirBarrier(string) error { return f.refuse() }
func (f *All) OnFlock(string, int) error           { return nil }

func (f *All) Count() int { return f.barriers }
