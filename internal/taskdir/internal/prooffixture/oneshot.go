package prooffixture

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// OneShot fails only the first directory barrier: the proof a
// write takes before it depends on the records the transaction read.
type OneShot struct {
	faultfixture.BaseFaultInjector
	fired bool
}

func (f *OneShot) OnDirBarrier(string) error {
	if f.fired {
		return nil
	}
	f.fired = true
	return errors.New("injected one-shot barrier failure")
}
