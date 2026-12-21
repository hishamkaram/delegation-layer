package connectorrequest

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"

	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Borrow(ctx context.Context, a commandinput.Values, origin *taskorigin.GatewayOrigin, store *taskdir.Store, td *taskdir.TaskDir) (*taskdir.ConnectorControlGuard, error) {
	if a.Connector.ExpectedRoot == "" {
		return nil, nil
	}
	_, _, _, _, err := td.PreparedIdentity()
	interaction := a.Command == "reply" || a.Command == "steer"
	if !interaction && a.Command != "cancel" {
		if err != nil {
			return nil, err
		}
		return store.BorrowConnectorTaskControlContext(ctx, td.TaskID, Selection(a, origin))
	}
	if err != nil {
		return nil, td.ProvePreparedRefusal(err)
	}
	guard, _, err := store.BorrowConnectorTaskMutationContext(ctx, td.TaskID, Selection(a, origin))
	if err != nil || !interaction {
		// Cancellation starts with its own durable task inspection.
		return guard, err
	}
	// The inbox transaction proves its own directory, not the task that
	// selected the recipient. Recheck root custody after the task proof.
	if err = prooferr.JoinOutcome(td.ProvePreparedRead(nil), guard.Validate(ctx)); err != nil {
		return nil, err
	}
	return guard, nil
}
