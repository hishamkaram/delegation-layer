package taskdir

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

// taskDisappearance reports whether err records only that task files were
// absent: plain absence, or an evidence fault whose every concrete cause is
// absence, as when a dependency vanished after an earlier read. Identity,
// cancellation and any concrete corruption, I/O or bare evidence fault keep
// err a fault. It does not attribute the absence; ClassifyTaskAbsence does.
func taskDisappearance(err error) bool {
	if task.RecordAbsent(err) {
		return true
	}
	if !errors.Is(err, task.ErrEvidenceFault) || !errors.Is(err, fs.ErrNotExist) ||
		errors.Is(err, task.ErrIdentityMismatch) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	return absenceOnly(err)
}

// absenceOnly walks err's cause tree. A leaf must be absence. A joined or
// multi-wrapped node may also carry the ErrEvidenceFault marker beside an
// absence cause; a node whose only cause is the marker is a concrete fault.
func absenceOnly(err error) bool {
	if errors.Is(err, fs.ErrNotExist) && !errors.Is(err, task.ErrEvidenceFault) {
		return task.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, fs.ErrNotExist) })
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
	if !errors.Is(err, task.ErrEvidenceFault) {
		return false
	}
	_, joined := err.(interface{ Unwrap() []error })
	return !joined && errors.Unwrap(err) == nil
}

// retiredScanCandidate reports whether a task-directory entry enumerated under
// parent vanished because its task was retired. Only tasks/ entries qualify;
// any other candidate failure stays the caller's fault.
func (s *Store) retiredScanCandidate(ctx context.Context, parent, name string, candidateErr error) bool {
	if candidateErr == nil || parent != filepath.Join(s.Root, "tasks") {
		return false
	}
	return errors.Is(s.ClassifyTaskAbsence(ctx, name, candidateErr), task.ErrTaskPruned)
}

// ClassifyTaskTargetFailure applies ClassifyTaskAbsence to a failure to reach
// task id and reports whether the classification replaced err: with
// ErrTaskPruned for a retired task, or with the retirement-evidence fault
// that kept a disappearance from being attributed. An unchanged err, including
// the absence of a task that was never retired, reports false.
func (s *Store) ClassifyTaskTargetFailure(ctx context.Context, id string, err error) (error, bool) {
	if err == nil || !taskDisappearance(err) {
		return err, false
	}
	classified := s.ClassifyTaskAbsence(ctx, id, err)
	return classified, !taskDisappearance(classified)
}

// ReadTaskRetirementContext returns the task's validated retirement record, or
// nil without error when none exists. It creates nothing.
func (r *ReadOnlyStore) ReadTaskRetirementContext(ctx context.Context, id string) (*task.TaskRetirementRecord, error) {
	return r.store.ReadTaskRetirementContext(ctx, id)
}

// classifyTaskRead reports a task read that failed because the task was
// retired as ErrTaskPruned. Every other error is returned unchanged.
func (r *ReadOnlyStore) classifyTaskRead(ctx context.Context, id string, err *error) {
	*err = r.store.ClassifyTaskAbsence(ctx, id, *err)
}

// TaskRetiredContext reports whether id names a retired task: its task
// directory is absent and a valid retirement record for this root and ID
// exists. A present directory is never retired, whatever records exist.
func (s *Store) TaskRetiredContext(ctx context.Context, id string) (bool, error) {
	if err := task.ValidateTaskID(id); err != nil {
		return false, err
	}
	present, err := s.entryExists(filepath.Join(s.Root, "tasks", id))
	if err != nil && !task.RecordAbsent(err) {
		return false, err
	}
	if present {
		return false, nil
	}
	record, err := s.ReadTaskRetirementContext(ctx, id)
	return record != nil, err
}

// DropRetiredTaskFailure is for maintenance passes that look only for
// unfinished work in listed tasks. A task retired after it was listed holds
// none, because retirement required proven closure, so a failure that only
// records its files' disappearance is dropped. Retirement proves nothing about
// other causes: an interruption, an I/O or Close fault, or any cause joined to
// the disappearance keeps the whole failure. A present task directory keeps
// its failure, and an unreadable retirement record is joined to it.
func (s *Store) DropRetiredTaskFailure(ctx context.Context, id string, err error) error {
	if err == nil || !taskDisappearance(err) {
		return err
	}
	retired, retiredErr := s.TaskRetiredContext(ctx, id)
	if retiredErr != nil {
		return errors.Join(err, retiredErr)
	}
	if retired {
		return nil
	}
	return err
}
