package prooffault

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// Counted counts directory proofs and fails the one numbered
// fail; a negative fail only counts.
type Counted struct {
	faultfixture.BaseFaultInjector
	Fail int
	seen int
}

func (f *Counted) OnDirBarrier(string) error {
	f.seen++
	if f.seen == f.Fail {
		return errors.New("injected dependency proof failure")
	}
	return nil
}

func (f *Counted) Seen() int { return f.seen }

type Directory struct {
	faultfixture.BaseFaultInjector
	Dir   string
	Cause error
}

func (f *Directory) OnDirBarrier(path string) error {
	if path == f.Dir {
		return f.Cause
	}
	return nil
}
