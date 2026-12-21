// Package cancelintent owns the durable identity of origin cancellation requests.
package cancelintent

import (
	"context"
	"errors"

	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// RequestID proves or creates the one cancellation ID for an existing reference.
func RequestID(ctx context.Context, store *taskdir.Store, id string) (requestID string, resultErr error) {
	journal, err := store.OpenRemoteReferenceContext(ctx, id, false)
	if err != nil {
		return "", err
	}
	defer func() { resultErr = errors.Join(resultErr, journal.Close()) }()
	transaction := func(fn func(*taskdir.ControlTransaction) error) error { return journal.WithLock(ctx, fn) }
	return taskdir.ControlValue(transaction, func(tx *taskdir.ControlTransaction) (string, error) {
		var control remoteprotocol.Control
		err := tx.Read("cancel-intent.json", &control)
		if err == nil {
			return control.ID, recordid.ValidateTaskID(control.ID)
		}
		if !task.RecordAbsent(err) {
			return "", err
		}
		id, err := randomid.NewTaskID()
		if err != nil {
			return "", err
		}
		_, err = tx.Put("cancel-intent.json", remoteprotocol.Control{ID: id})
		return id, err
	})
}
