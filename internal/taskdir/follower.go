package taskdir

import (
	"context"
	"errors"
	"path/filepath"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/interactionjournal"
)

// InteractionFollower reads one task's journal once, so that watching a task
// does not read its whole journal again for every new record. It keeps only
// what the journal itself says; State adds what other records prove.
type InteractionFollower struct {
	reader  *ReadOnlyStore
	id      string
	journal interactionjournal.Snapshot
}

// FollowInteraction starts before the first record of the task's journal.
func (r *ReadOnlyStore) FollowInteraction(id string) *InteractionFollower {
	return &InteractionFollower{reader: r, id: id, journal: interactionjournal.New()}
}

// Read returns the records added since the last call. Beside an error it
// returns the records before the damaged one; the follower cannot pass it.
func (f *InteractionFollower) Read(ctx context.Context) (events []taskinteraction.InteractionEvent, resultErr error) {
	resultErr = f.reader.readTaskView(ctx, f.id, func(td *TaskDir) error {
		var err error
		events, err = td.laterInteractionRecords(&f.journal)
		return err
	})
	return events, resultErr
}

// Sequence is the last record read.
func (f *InteractionFollower) Sequence() uint64 { return f.journal.Cursor }

// Closed reports that the journal's own closing record was read.
func (f *InteractionFollower) Closed() bool { return f.journal.Closed }

// Complete reports that nobody is saving a record. Once the task is proven
// closed no new message is accepted, so its journal then stays as it is.
func (f *InteractionFollower) Complete(ctx context.Context) (complete bool, resultErr error) {
	resultErr = f.reader.probeTaskLocks(ctx, f.id, func(td *TaskDir) (operationErr error) {
		lock, err := td.store.openExistingLock(filepath.Join(td.Dir, ".interaction.lock"), filelease.LockLevelRun)
		if task.RecordAbsent(err) {
			complete = true
			return nil
		}
		if err != nil {
			return err
		}
		defer func() { operationErr = errors.Join(operationErr, lock.Close()) }()
		complete, operationErr = td.lockFree(lock)
		return operationErr
	})
	return complete, resultErr
}

// Skipped reports that the journal goes on after a record that is missing.
// Read stops at such a gap as it does at the journal's end.
func (f *InteractionFollower) Skipped(ctx context.Context) (skipped bool, resultErr error) {
	resultErr = f.reader.readTaskView(ctx, f.id, func(td *TaskDir) error {
		directory, err := td.store.openDir(filepath.Join(td.Dir, "interaction"))
		if task.RecordAbsent(err) {
			return nil
		}
		if err != nil {
			return err
		}
		names, err := directory.Readdirnames(-1)
		if err = errors.Join(err, directory.Close()); err != nil {
			return err
		}
		next := f.journal.Cursor + 1
		later := func(name string) bool {
			sequence, record := interactionjournal.Sequence(name)
			return record && sequence > next
		}
		skipped = !slices.Contains(names, interactionjournal.Name(next)) && slices.ContainsFunc(names, later)
		return nil
	})
	return skipped, resultErr
}

// State is ReadTaskInteractionState for the records read so far.
func (f *InteractionFollower) State(ctx context.Context) (state *taskinteraction.InteractionState, resultErr error) {
	resultErr = f.reader.readInteractiveTask(ctx, f.id, func(td *TaskDir) error {
		observed, err := td.observeInteraction(ctx, f.journal.InteractionState)
		if err != nil {
			return err
		}
		// Applying the next record changes the journal's own lists in place.
		observed.PendingRequests = slices.Clone(observed.PendingRequests)
		observed.Deliveries = slices.Clone(observed.Deliveries)
		state = &observed
		return nil
	})
	return state, resultErr
}
