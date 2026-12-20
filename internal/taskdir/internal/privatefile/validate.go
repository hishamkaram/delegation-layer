package privatefile

import (
	"os"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/privatestat"
	"golang.org/x/sys/unix"
)

// MetadataError is unsafe metadata observed on an opened store path.
// It carries no class: an opener refuses the path as an evidence fault,
// while a durability barrier reports it only as the cause of its failure.
type MetadataError struct {
	problem string
	path    string
}

func (e *MetadataError) Error() string { return e.problem + " on " + e.path }

// Validate refuses a file whose metadata is unsafe for the store,
// as an evidence fault; a failure to observe the metadata keeps its cause.
func Validate(f *os.File, directory bool) error {
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		return err
	}
	switch privatestat.Check(&st, os.Geteuid(), directory) {
	case privatestat.Accepted:
		return nil
	case privatestat.UnexpectedType:
		return prooferr.Classify(task.ErrEvidenceFault, &MetadataError{problem: "unexpected file type", path: f.Name()})
	case privatestat.UnsafeOwnerOrMode:
		return prooferr.Classify(task.ErrEvidenceFault, &MetadataError{problem: "unsafe owner or mode", path: f.Name()})
	default:
		return prooferr.Classify(task.ErrEvidenceFault, &MetadataError{problem: "unsafe owner or mode", path: f.Name()})
	}
}
