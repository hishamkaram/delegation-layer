package retirementfault

import (
	"errors"
	"sync/atomic"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// Removal fails the reclaim removal of the failAt-th trash entry.
type Removal struct {
	faultfixture.BaseFaultInjector
	failAt int32
	calls  atomic.Int32
}

func (f *Removal) OnRetirementRename(string, string) error { return nil }
func (f *Removal) OnRetirementBarrier(string) error        { return nil }
func (f *Removal) OnRetirementReclaim(string) error {
	if f.calls.Add(1) == f.failAt {
		return errors.New("injected reclaim removal fault")
	}
	return nil
}

func ReclaimAt(failAt int32) *Removal { return &Removal{failAt: failAt} }

// ReclaimProof fails every retirement barrier once armed, so the
// reclamation of a retired task cannot prove its retirement.
type ReclaimProof struct {
	faultfixture.BaseFaultInjector
	armed atomic.Bool
}

func (f *ReclaimProof) OnRetirementRename(string, string) error { return nil }
func (f *ReclaimProof) OnRetirementReclaim(string) error        { return nil }
func (f *ReclaimProof) OnRetirementBarrier(string) error {
	if f.armed.Load() {
		return errors.New("injected reclaim proof failure")
	}
	return nil
}

func (f *ReclaimProof) SetArmed(armed bool) { f.armed.Store(armed) }
