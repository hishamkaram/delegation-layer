package prooffixture

import (
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// Barrier fails the proof of one record directory while armed and
// counts every directory barrier of its store.
//
// Creating a directory and proving one reach the same hook, and only the
// proof is the fault's subject. A creation walks down the path: it barriers
// the parent as an entry of the grandparent, then the directory itself. So a
// barrier of the target that directly follows the grandparent's entry barrier
// belongs to a creation; every other barrier of the target is a proof.
type Barrier struct {
	faultfixture.BaseFaultInjector

	target   string
	armed    bool
	creating bool
	barriers int
	refused  int
}

func (f *Barrier) OnDirBarrier(path string) error {
	f.barriers++
	creating := f.creating
	f.creating = false
	if path != f.target || creating || !f.armed {
		return nil
	}
	f.refused++
	return errors.New("injected proof barrier failure")
}

func (f *Barrier) OnParentDirBarrier(path string) error {
	f.barriers++
	f.creating = path == filepath.Dir(filepath.Dir(f.target))
	return nil
}

func (f *Barrier) OnPostLinkDirBarrier(string) error {
	f.barriers++
	f.creating = false
	return nil
}

func NewBarrier(target string, armed bool) *Barrier { return &Barrier{target: target, armed: armed} }
func (f *Barrier) Disarm()                          { f.armed = false }
func (f *Barrier) ResetRefusals()                   { f.refused = 0 }
func (f *Barrier) Refused() int                     { return f.refused }
func (f *Barrier) Barriers() int                    { return f.barriers }
