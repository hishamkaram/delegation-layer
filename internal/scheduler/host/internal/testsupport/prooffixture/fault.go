package prooffixture

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// ProofFault fails the proof of the scheduler host record directory
// while armed. The client reads through an existing passive reader and
// creates nothing, so every barrier of that directory it issues is a proof.
type ProofFault struct {
	faultfixture.BaseFaultInjector
	Directory string
	Armed     bool
	Refused   int
}

func (f *ProofFault) OnDirBarrier(path string) error {
	if !f.Armed || path != f.Directory {
		return nil
	}
	f.Refused++
	return errors.New("injected scheduler host proof failure")
}
