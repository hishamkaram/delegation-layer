package retirementfault

import (
	"errors"
	"sync/atomic"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// proof fails the proof of one task directory.
type proof struct {
	faultfixture.BaseFaultInjector
	directory string
}

func (f *proof) OnDirBarrier(path string) error {
	if path == f.directory {
		return errors.New("injected task proof failure")
	}
	return nil
}

func TaskProof(directory string) *proof { return &proof{directory: directory} }

// CandidateFault fails the proof of one task directory before
// retention is active and counts reclamations.
type CandidateFault struct {
	proof
	reclaimed atomic.Int32
}

func (f *CandidateFault) OnRetirementRename(string, string) error { return nil }
func (f *CandidateFault) OnRetirementBarrier(string) error        { return nil }
func (f *CandidateFault) OnRetirementReclaim(string) error {
	f.reclaimed.Add(1)
	return nil
}

func Candidate(directory string) *CandidateFault {
	return &CandidateFault{proof: proof{directory: directory}}
}
func (f *CandidateFault) Reclaims() int32 { return f.reclaimed.Load() }

// ActivationFault fails the root barrier that makes retention's
// activation durable.
type ActivationFault struct {
	faultfixture.BaseFaultInjector
	root string
}

func (f *ActivationFault) OnRetirementRename(string, string) error { return nil }
func (f *ActivationFault) OnRetirementReclaim(string) error        { return nil }
func (f *ActivationFault) OnRetirementBarrier(directory string) error {
	if directory == f.root {
		return errors.New("injected root activation barrier fault")
	}
	return nil
}

func Activation(root string) *ActivationFault { return &ActivationFault{root: root} }
