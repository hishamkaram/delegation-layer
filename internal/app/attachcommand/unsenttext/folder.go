// Package unsenttext keeps what a person wrote for the task of a watch in the
// folder of that task.
package unsenttext

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/attachcommand/pinned"
	"github.com/hishamkaram/delegation-layer/internal/task/unsent"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Folder serves one window. Recover needs the store of the watch, so it is usable
// only while the watch opens. Everything else stays usable after it.
type Folder struct {
	Task  pinned.Task
	Store *taskdir.ReadOnlyStore
}

func (f Folder) Recover(ctx context.Context) (unsent.Found, error) {
	text, err := f.Store.RecoverUnsent(ctx, f.Task.ID)
	if text.Slot == nil {
		return unsent.Found{}, err
	}
	return unsent.Found{Slot: slot{f.Task, text.Slot}, Written: text.Written, More: text.More}, err
}

func (f Folder) Claim(ctx context.Context) (unsent.Slot, error) {
	var held *taskdir.UnsentSlot
	err := f.Task.Change(ctx, func(td *taskdir.TaskDir) (err error) {
		held, err = td.ClaimUnsent(ctx)
		return err
	})
	if err != nil {
		if held != nil {
			err = errors.Join(err, held.Release())
		}
		return nil, err
	}
	return slot{f.Task, held}, nil
}

type slot struct {
	task pinned.Task
	held *taskdir.UnsentSlot
}

func (s slot) Keep(ctx context.Context, written unsent.Written) error {
	return s.task.Change(ctx, func(td *taskdir.TaskDir) error { return td.KeepUnsent(ctx, s.held, written) })
}

func (s slot) Release() error { return s.held.Release() }
