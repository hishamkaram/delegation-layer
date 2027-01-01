// Package pinned changes the one task that a watch follows, in the root where
// the watch found it.
package pinned

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/storeaccess"
	"github.com/hishamkaram/delegation-layer/internal/app/tasktarget"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type Task struct {
	Root     string
	Registry predicate.Registry
	// Pin is the root that is watched, so a replaced root is not changed.
	Pin taskdir.RootPin
	ID  string
}

// Change holds the store open only for one change, as the commands do.
func (t Task) Change(ctx context.Context, change func(*taskdir.TaskDir) error) (resultErr error) {
	store, err := storeaccess.Open(ctx, t.Root, func() predicate.Registry { return t.Registry }, &t.Pin, false)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, store.Close()) }()
	// A task retired meanwhile is reported as pruned.
	defer func() { resultErr = tasktarget.Classify(ctx, store, t.ID, resultErr) }()
	td, err := store.OpenTask(t.ID)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, td.Close()) }()
	return change(td)
}
