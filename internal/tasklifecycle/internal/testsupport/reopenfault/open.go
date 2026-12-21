package reopenfault

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

type captureProofFault struct {
	faultfixture.BaseFaultInjector
	taskDirectory string
}

func (f captureProofFault) OnDirBarrier(path string) error {
	if path == f.taskDirectory {
		return errors.New("task preparation proof failed")
	}
	return nil
}

func New(directory string) *captureProofFault {
	return &captureProofFault{taskDirectory: directory}
}

func OpenStore(dir string, afterLoad bool) func(string, bool) (*taskdir.Store, error) {
	return func(root string, _ bool) (*taskdir.Store, error) {
		store, err := taskdir.OpenStore(root)
		if err == nil && !afterLoad {
			store.SetFaultInjector(New(dir))
		}
		afterLoad = false
		return store, err
	}
}
