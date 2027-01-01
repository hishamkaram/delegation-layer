package privatefile

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/privatestat"
	"golang.org/x/sys/unix"
)

// MetadataError is unsafe metadata observed on an opened store path.
// It carries no class: an opener refuses the path as an evidence fault,
// while a durability barrier reports it only as the cause of its failure.
type MetadataError struct {
	// Directory reports that the refused path was opened as a directory.
	Directory bool
	// WrongType reports that the path is not the expected kind of file at all,
	// so no owner or mode makes it usable.
	WrongType bool
	problem   string
	path      string
}

func (e *MetadataError) Error() string { return e.problem + " on " + e.path }

// Name is the last element of the refused path.
func (e *MetadataError) Name() string { return filepath.Base(filepath.Clean(e.path)) }

// UnsafeOnly returns the refusal of unsafe metadata when it is the whole error.
// Every reader above Validate may add the evidence class again. The bare class
// says nothing of its own; one with a detail is another refusal.
func UnsafeOnly(err error) (*MetadataError, bool) {
	var unsafe *MetadataError
	if !errors.As(err, &unsafe) {
		return nil, false
	}
	detailed := prooferr.AnyErrorNode(err, func(node error) bool {
		return prooferr.ExactCause(errors.Unwrap(node), task.ErrEvidenceFault)
	})
	return unsafe, !detailed && prooferr.AllErrorCauses(err, func(cause error) bool {
		return prooferr.ExactCause(cause, task.ErrEvidenceFault) || errors.Is(unsafe, cause)
	})
}

// Validate refuses a file whose metadata is unsafe for the store,
// as an evidence fault; a failure to observe the metadata keeps its cause.
func Validate(f *os.File, directory bool) error {
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		return err
	}
	wrongType := !privatestat.HasType(&st, directory)
	switch privatestat.Check(&st, os.Geteuid(), directory) {
	case privatestat.Accepted:
		return nil
	case privatestat.UnexpectedType:
		return prooferr.Classify(task.ErrEvidenceFault, &MetadataError{Directory: directory, WrongType: wrongType, problem: "unexpected file type", path: f.Name()})
	case privatestat.UnsafeOwnerOrMode:
		return prooferr.Classify(task.ErrEvidenceFault, &MetadataError{Directory: directory, WrongType: wrongType, problem: "unsafe owner or mode", path: f.Name()})
	default:
		return prooferr.Classify(task.ErrEvidenceFault, &MetadataError{Directory: directory, WrongType: wrongType, problem: "unsafe owner or mode", path: f.Name()})
	}
}
