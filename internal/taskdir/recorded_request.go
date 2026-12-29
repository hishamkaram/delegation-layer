package taskdir

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prepared"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
)

// RecordedRequest reads a validated immutable request even when initialization
// stopped before meta.json. It grants no launch authority: submission/recovery
// must still validate the complete prepared set and its guards.
func (td *TaskDir) RecordedRequest() (*taskspec.TaskRecord, error) {
	data, err := td.store.readBytes(filepath.Join(td.Dir, "task.json"), controlrecord.MaxControlRecordSize)
	if err != nil {
		return nil, err
	}
	request, err := prepared.DecodeRequest(td.store.RootID, td.TaskID, data)
	if err != nil {
		return nil, recordfault.Content(err)
	}
	return &request, nil
}

// SavedRequest returns the proven request saved under a task ID, whether or not
// its creation finished. exists is false while creation can still save one: it
// may have stopped before task.json. A request that cannot be read or proven,
// or that is missing after submission or launch began, exists and returns its
// error. So does a task that has records but lacks a lock.
func (s *Store) SavedRequest(taskID string) (request *taskspec.TaskRecord, exists bool, resultErr error) {
	td, exists, err := s.openSavedTask(taskID)
	if err != nil || !exists {
		return nil, exists, err
	}
	defer func() { resultErr = errors.Join(resultErr, td.Close()) }()
	// Read the guards first: a creation that finishes meanwhile then shows its
	// request, and cannot look damaged.
	guarded, err := td.launchGuarded()
	if err != nil {
		return nil, true, err
	}
	request, err = td.RecordedRequest()
	if task.RecordAbsent(err) {
		_, err = prepared.MatchFragment("task.json", nil, nil, guarded, err)
		return nil, err != nil, td.ProvePreparedRefusal(err)
	}
	if err = td.ProvePreparedRead(err); err != nil {
		return nil, true, err
	}
	return request, true, nil
}

// openSavedTask opens a task that may not exist yet. Creation makes both locks
// before the first record, so records without a lock are damage: treating them
// as an unsaved task would let recovery release the workspace of a real one.
func (s *Store) openSavedTask(taskID string) (*TaskDir, bool, error) {
	td, err := s.OpenTask(taskID)
	if !task.RecordAbsent(err) {
		return td, err == nil, err
	}
	unrecorded, err := s.allowInitialLocks(filepath.Join(s.Root, "tasks", taskID))
	if task.RecordAbsent(err) {
		// The task has no directory.
		return nil, false, nil
	}
	if err != nil || unrecorded {
		return nil, false, err
	}
	// A concurrent creation can save its records after the first attempt.
	td, err = s.OpenTask(taskID)
	if task.RecordAbsent(err) {
		return nil, true, fmt.Errorf("%w: task records have no lock", task.ErrEvidenceFault)
	}
	return td, err == nil, err
}
