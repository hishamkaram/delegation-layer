package repairfixture

import (
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

var errInjectedTaskProof = errors.New("injected task directory proof failure")

// TaskBarrier fails every barrier that would prove the records of
// one task directory: a directory acknowledgement and a record publication
// or replay acknowledgement inside it.
type TaskBarrier struct {
	faultfixture.BaseFaultInjector
	Directory string
}

func (f *TaskBarrier) OnDirBarrier(path string) error {
	if path == f.Directory {
		return errInjectedTaskProof
	}
	return nil
}

func (f *TaskBarrier) OnPostLinkDirBarrier(path string) error {
	if filepath.Dir(path) == f.Directory {
		return errInjectedTaskProof
	}
	return nil
}
