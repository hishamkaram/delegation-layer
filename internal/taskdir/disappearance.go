package taskdir

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/disappearance"
)

// classifyScanCandidate keeps a failed retirement lookup beside the original
// scan fault. Only a proven retirement in tasks/ removes an enumerated name.
func (s *Store) classifyScanCandidate(ctx context.Context, parent, name string, candidateErr error) error {
	if candidateErr == nil || parent != filepath.Join(s.Root, "tasks") {
		return candidateErr
	}
	return s.ClassifyTaskAbsence(ctx, name, candidateErr)
}

// ClassifyTaskTargetFailure applies ClassifyTaskAbsence to a failure to reach
// task id and reports whether the classification replaced err: with
// ErrTaskPruned for a retired task, or with the retirement-evidence fault
// that kept a disappearance from being attributed. An unchanged err, including
// the absence of a task that was never retired, reports false.
func (s *Store) ClassifyTaskTargetFailure(ctx context.Context, id string, err error) (error, bool) {
	if err == nil || !disappearance.Only(err) {
		return err, false
	}
	classified := s.ClassifyTaskAbsence(ctx, id, err)
	return classified, !disappearance.Only(classified)
}

// ReadTaskRetirementContext returns the task's validated retirement record, or
// nil without error when none exists. It creates nothing.
func (r *ReadOnlyStore) ReadTaskRetirementContext(ctx context.Context, id string) (*taskretirement.TaskRetirementRecord, error) {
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
	if err := recordid.ValidateTaskID(id); err != nil {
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
	if err == nil || !disappearance.Only(err) {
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
