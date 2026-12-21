package prooffixture

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// FinalBarrier refuses the barriers of one directory after the first
// permit ones while armed, and counts every barrier of that directory.
type FinalBarrier struct {
	faultfixture.BaseFaultInjector

	target   string
	armed    bool
	permit   int
	barriers int
	refused  int
}

func (f *FinalBarrier) OnDirBarrier(path string) error {
	if path != f.target {
		return nil
	}
	f.barriers++
	if !f.armed || f.barriers <= f.permit {
		return nil
	}
	f.refused++
	return errors.New("injected final proof barrier failure")
}

func NewFinalBarrier(target string) *FinalBarrier { return &FinalBarrier{target: target} }
func (f *FinalBarrier) ArmLast()                  { f.permit, f.barriers, f.armed = f.barriers-1, 0, true }
func (f *FinalBarrier) Disarm()                   { f.armed = false }
func (f *FinalBarrier) Refused() int              { return f.refused }
func (f *FinalBarrier) Barriers() int             { return f.barriers }
