package prooffixture

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// TaskDirectoryBarrierFault fails the barrier of one directory.
type TaskDirectoryBarrierFault struct {
	faultfixture.BaseFaultInjector
	target string
}

func (f *TaskDirectoryBarrierFault) OnDirBarrier(path string) error {
	if path == f.target {
		return errors.New("injected task directory barrier failure")
	}
	return nil
}

// EveryDirectoryProofFault counts and fails every read-side directory proof.
type EveryDirectoryProofFault struct {
	faultfixture.BaseFaultInjector
	proofs int
}

func (f *EveryDirectoryProofFault) OnDirBarrier(string) error {
	f.proofs++
	return errors.New("injected directory barrier failure")
}

func (f *EveryDirectoryProofFault) OnPostLinkDirBarrier(string) error {
	return f.OnDirBarrier("")
}

func FailDirectory(target string) *TaskDirectoryBarrierFault {
	return &TaskDirectoryBarrierFault{target: target}
}
func (f *EveryDirectoryProofFault) Proofs() int { return f.proofs }
