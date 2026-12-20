package repairfixture

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// ReceiptBarrier fails the barrier of the runner repair journal.
type ReceiptBarrier struct {
	faultfixture.BaseFaultInjector
	Directory string
}

func (f *ReceiptBarrier) OnDirBarrier(path string) error {
	if path == f.Directory {
		return errors.New("injected runner repair journal barrier failure")
	}
	return nil
}
