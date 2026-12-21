package submissionfixture

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// link links a submission while the task directory is being
// proven, as a concurrent publisher that has not reached its own barrier.
type link struct {
	faultfixture.BaseFaultInjector
	directory string
	record    []byte
	linked    bool
	err       error
}

func (f *link) OnDirBarrier(path string) error {
	if path == f.directory && !f.linked {
		f.linked = true
		f.err = os.WriteFile(filepath.Join(f.directory, "submit.json"), f.record, 0o600)
	}
	return nil
}

type guard struct {
	link
	proofs int
}

func (f *guard) OnDirBarrier(path string) error {
	if path != f.directory {
		return nil
	}
	f.proofs++
	if f.linked {
		return errors.New("failed proof of newly read submission")
	}
	return f.link.OnDirBarrier(path)
}

func DuringProof(directory string, record []byte) *link {
	return &link{directory: directory, record: record}
}

func RefuseAfterLink(directory string, record []byte) *guard {
	return &guard{link: link{directory: directory, record: record}}
}
func (f *guard) Proofs() int { return f.proofs }
func (f *link) Linked() bool { return f.linked }
func (f *link) Err() error   { return f.err }
