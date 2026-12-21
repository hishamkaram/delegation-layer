package stage

import (
	"errors"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// CleanupFaults returns only the staged-cleanup faults within err, each
// as taskdir reported it, or nil when it has none.
func CleanupFaults(err error) error {
	var faults []error
	prooferr.AnyErrorNode(err, func(node error) bool {
		if stageCleanupNode(node) {
			faults = append(faults, node)
		}
		return false
	})
	return errors.Join(faults...)
}

// stageCleanupNode reports taskdir's staged-cleanup fault: ErrStageCleanup
// joined directly with its cause.
func stageCleanupNode(err error) bool {
	joined, ok := err.(interface{ Unwrap() []error })
	return ok && slices.Contains(joined.Unwrap(), task.ErrStageCleanup)
}

// OnlyStageCleanup reports whether every fault in err is a staged-cleanup
// fault: a publication whose record committed and left only an orphaned
// stage. A cleanup fault beside any other fault, such as a failed proof, is
// not.
func OnlyStageCleanup(err error) bool {
	if stageCleanupNode(err) {
		return true
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		children := joined.Unwrap()
		for _, child := range children {
			if !OnlyStageCleanup(child) {
				return false
			}
		}
		return len(children) > 0
	}
	if wrapped, ok := err.(interface{ Unwrap() error }); ok {
		return OnlyStageCleanup(wrapped.Unwrap())
	}
	return false
}

// PutCommitted reports whether a put confirmed its record: it created the
// record or proved an exact winner, with no fault or only a staged-cleanup
// one. A created record beside any other fault, or an uncertain write, is
// not confirmed.
func PutCommitted(err error) bool {
	return err == nil || OnlyStageCleanup(err)
}
