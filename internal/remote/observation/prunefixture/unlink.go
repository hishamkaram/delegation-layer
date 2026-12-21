package prunefixture

import (
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

type Fault struct {
	faultfixture.BaseFaultInjector
	failure error
}

func (f *Fault) OnCleanupUnlink(path string) error {
	if strings.HasPrefix(filepath.Base(path), "observation-") {
		return f.failure
	}
	return nil
}

func New(failure error) *Fault { return &Fault{failure: failure} }
