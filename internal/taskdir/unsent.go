package taskdir

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/unsent"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/stagename"
)

// UnsentSlot is the lease of one window on one file for a person's unsent text.
// Only its holder reads or writes that file. The lease outlives the store: it ends
// with Release, or with the process.
type UnsentSlot struct {
	path string
	// stage is the name of the new file while the slot is saved. It belongs to the
	// slot, so that the next holder finds and removes what a crash left there.
	stage string
	lock  *filelease.LockFile
}

func (s *UnsentSlot) Release() error { return s.lock.Close() }

// openUnsent leases the slot with this number. The slots of a task have the numbers
// from 1 on without a gap, because their locks stay. It does not wait: the error is
// ErrLockBusy while a window has the slot.
func (td *TaskDir) openUnsent(ctx context.Context, number int, create bool) (*UnsentSlot, error) {
	open := td.store.openExistingLock
	if create {
		open = td.store.openLock
	}
	lock, err := open(filepath.Join(td.Dir, fmt.Sprintf(".unsent-%d.lock", number)), filelease.LockLevelNone)
	if err != nil {
		return nil, err
	}
	if err = lock.LockEXNonblockingContext(ctx); err != nil {
		// A lock that does not close says nothing about another window.
		if closeErr := lock.Close(); closeErr != nil {
			return nil, closeErr
		}
		return nil, err
	}
	return &UnsentSlot{
		path:  filepath.Join(td.Dir, fmt.Sprintf("unsent-%d.json", number)),
		stage: stagename.Name(fmt.Sprintf("%032x", number)),
		lock:  lock,
	}, nil
}

func (td *TaskDir) readUnsent(ctx context.Context, slot *UnsentSlot) (unsent.Written, error) {
	data, err := td.store.readBytesContext(ctx, slot.path, unsent.MaxSize)
	if task.RecordAbsent(err) {
		return unsent.Written{}, nil
	}
	var written unsent.Written
	if err == nil {
		written, err = unsent.Decode(td.store.RootID, td.TaskID, data)
	}
	if err != nil {
		return unsent.Written{}, fmt.Errorf("%s: %w; it stays in %s", filepath.Base(slot.path), err, td.Dir)
	}
	return written, nil
}

// UnsentText is what a window that is gone left, and its slot. Slot is nil if there
// is nothing.
type UnsentText struct {
	Slot    *UnsentSlot
	Written unsent.Written
	// More means that other windows that are gone left something too.
	More bool
}

// RecoverUnsent leases a slot that holds something. It creates and changes nothing.
// What cannot be read stays as it is, and the error names it beside the found text.
func (r *ReadOnlyStore) RecoverUnsent(ctx context.Context, id string) (found UnsentText, err error) {
	var unreadable error
	err = r.readTaskView(ctx, id, func(td *TaskDir) error {
		found, unreadable = td.recoverUnsent(ctx)
		return nil
	})
	if err != nil && found.Slot != nil {
		err = errors.Join(err, found.Slot.Release())
		found = UnsentText{}
	}
	return found, errors.Join(unreadable, err)
}

func (td *TaskDir) recoverUnsent(ctx context.Context) (found UnsentText, resultErr error) {
	for number := 1; ; number++ {
		slot, err := td.openUnsent(ctx, number, false)
		switch {
		case task.RecordAbsent(err):
			return found, resultErr
		case errors.Is(err, task.ErrLockBusy):
			continue
		case err != nil:
			return found, errors.Join(resultErr, err)
		}
		written, err := td.readUnsent(ctx, slot)
		resultErr = errors.Join(resultErr, err)
		found.More = found.More || found.Slot != nil && !written.Empty()
		// What is unclear comes first: a person who does not know of it could do the
		// same again.
		if !written.Empty() && (found.Slot == nil || written.Unclear() && !found.Written.Unclear()) {
			slot, found.Slot, found.Written = found.Slot, slot, written
		}
		if slot != nil {
			resultErr = errors.Join(resultErr, slot.Release())
		}
	}
}

// ClaimUnsent leases an empty slot. A file that cannot be read is not empty.
func (td *TaskDir) ClaimUnsent(ctx context.Context) (*UnsentSlot, error) {
	// A task that is gone gets no new lock.
	if _, _, err := td.PreparedRecords(); err != nil {
		return nil, err
	}
	for number := 1; ; number++ {
		slot, err := td.openUnsent(ctx, number, false)
		last := task.RecordAbsent(err)
		if last {
			slot, err = td.openUnsent(ctx, number, true)
		}
		if errors.Is(err, task.ErrLockBusy) {
			continue
		}
		if err != nil {
			return nil, err
		}
		written, err := td.readUnsent(ctx, slot)
		if err == nil && written.Empty() {
			return slot, nil
		}
		if releaseErr := slot.Release(); releaseErr != nil || last && err != nil {
			return nil, errors.Join(err, releaseErr)
		}
	}
}

// KeepUnsent replaces everything in a slot of this task. The file is the only one
// in a task that is replaced and removed, because it is a person's draft and no
// evidence. It goes with the last draft. Beside an error the old or the new text is
// there.
func (td *TaskDir) KeepUnsent(ctx context.Context, slot *UnsentSlot, written unsent.Written) error {
	if filepath.Dir(slot.path) != td.Dir {
		return task.ErrInvalidPermit
	}
	if _, _, err := td.PreparedRecords(); err != nil {
		return err
	}
	if err := td.replaceUnsent(ctx, slot, written); err != nil {
		return err
	}
	return td.store.acknowledgeDirectory(td.Dir)
}

func (td *TaskDir) replaceUnsent(ctx context.Context, slot *UnsentSlot, written unsent.Written) error {
	if err := td.removeUnsent(filepath.Join(td.Dir, slot.stage)); err != nil {
		return err
	}
	if written.Empty() {
		return td.removeUnsent(slot.path)
	}
	data, err := unsent.Encode(td.store.RootID, td.TaskID, written)
	if err != nil {
		return err
	}
	return td.store.replaceFile(ctx, slot.stage, slot.path, data)
}

func (td *TaskDir) removeUnsent(path string) error {
	closeErr, err := td.store.unlink(path)
	if task.RecordAbsent(err) {
		err = nil
	}
	return errors.Join(err, closeErr)
}
