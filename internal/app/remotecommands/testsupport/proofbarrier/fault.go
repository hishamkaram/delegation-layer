package proofbarrier

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// Failure rejects every barrier for one selected directory until restored.
type Failure struct {
	faultfixture.BaseFaultInjector
	directory string
	message   string
	armed     bool
	refused   int
}

func Reject(directory, message string) *Failure {
	return &Failure{directory: directory, message: message, armed: true}
}
func (f *Failure) Restore()     { f.armed = false }
func (f *Failure) Refused() int { return f.refused }

func (f *Failure) OnDirBarrier(path string) error {
	if !f.armed || path != f.directory {
		return nil
	}
	f.refused++
	return errors.New(f.message)
}
