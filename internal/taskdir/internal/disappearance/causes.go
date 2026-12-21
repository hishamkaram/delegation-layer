package disappearance

import (
	"context"
	"errors"
	"io/fs"

	"github.com/hishamkaram/delegation-layer/internal/pathstate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

// Only reports whether err records only that task files were
// absent: plain absence, or an evidence fault whose every concrete cause is
// absence, as when a dependency vanished after an earlier read. Identity,
// cancellation and any concrete corruption, I/O or bare evidence fault keep
// err a fault. It does not attribute the absence; ClassifyTaskAbsence does.
func Only(err error) bool {
	// A failed proof is never a disappearance, whatever its leaves are.
	if errors.Is(err, prooferr.ErrUncertainDurability) {
		return false
	}
	if task.RecordAbsent(err) {
		return true
	}
	if !prooferr.DecisionIs(err, task.ErrEvidenceFault) || !prooferr.DecisionIs(err, fs.ErrNotExist) ||
		prooferr.DecisionIs(err, taskfault.ErrIdentityMismatch) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	return absenceOnly(err)
}

// absenceOnly walks err's cause tree. A leaf must be absence. A joined or
// multi-wrapped node may also carry the ErrEvidenceFault marker beside an
// absence cause; a node whose only cause is the marker is a concrete fault.
func absenceOnly(err error) bool {
	if prooferr.DecisionIs(err, fs.ErrNotExist) && !prooferr.DecisionIs(err, task.ErrEvidenceFault) {
		return pathstate.OnlyMissing(err)
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		absent := false
		for _, cause := range joined.Unwrap() {
			if evidenceFaultMarker(cause) {
				continue
			}
			if !absenceOnly(cause) {
				return false
			}
			absent = true
		}
		return absent
	}
	if cause := errors.Unwrap(err); cause != nil && !evidenceFaultMarker(cause) {
		return absenceOnly(cause)
	}
	return false
}

// evidenceFaultMarker reports the bare ErrEvidenceFault classification marker:
// a leaf that carries no cause of its own. A wrapper that adds a message, such
// as a digest mismatch, is a concrete fault rather than a marker.
func evidenceFaultMarker(err error) bool {
	if !prooferr.DecisionIs(err, task.ErrEvidenceFault) {
		return false
	}
	_, joined := err.(interface{ Unwrap() []error })
	return !joined && errors.Unwrap(err) == nil
}
