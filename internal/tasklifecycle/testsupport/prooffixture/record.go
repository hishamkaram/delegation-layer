package prooffixture

import (
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// ProofFault refuses the barrier that proves one task record while
// armed: after its link, or when an existing one is acknowledged.
type ProofFault struct {
	faultfixture.BaseFaultInjector
	record  string
	armed   bool
	refused int
}

func (f *ProofFault) OnPostLinkDirBarrier(path string) error {
	if !f.armed || filepath.Base(path) != f.record {
		return nil
	}
	f.refused++
	return errors.New("injected " + f.record + " barrier failure")
}

func Refuse(name string) *ProofFault { return &ProofFault{record: name, armed: true} }
func (f *ProofFault) Disarm()        { f.armed = false }
func (f *ProofFault) Refused() int   { return f.refused }
