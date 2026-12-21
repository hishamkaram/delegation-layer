package proofrefusal

import (
	"errors"
	"sync/atomic"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// Fault fails and counts every directory and lock barrier.
type Fault struct {
	faultfixture.BaseFaultInjector
	barriers atomic.Int32
}

func (f *Fault) refuse() error {
	f.barriers.Add(1)
	return errors.New("injected barrier failure")
}

func (f *Fault) OnDirBarrier(string) error           { return f.refuse() }
func (f *Fault) OnParentDirBarrier(string) error     { return f.refuse() }
func (f *Fault) OnPostLinkDirBarrier(string) error   { return f.refuse() }
func (f *Fault) OnLockFileBarrier(string) error      { return f.refuse() }
func (f *Fault) OnLockParentDirBarrier(string) error { return f.refuse() }

func (f *Fault) Count() int32 { return f.barriers.Load() }
