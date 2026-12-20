package origincommand

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"

	"github.com/hishamkaram/delegation-layer/internal/app/connectorview"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Control(ctx context.Context, a commandinput.Values, store *taskdir.Store, response controlresponse.Envelope) (controlresponse.Envelope, int, error) {
	c := a.Connector
	var err error
	switch c.Action {
	case "barrier":
		state, transitionErr := store.OriginBarrierContext(ctx, c.GatewayID, c.RecoveryID, c.ExpectedGeneration, c.Generation, c.ExpectedRoot)
		response.Connector.OriginBarrier, err = connectorview.Barrier(state), transitionErr
	case "inventory":
		inventory, readErr := store.OriginInventoryContext(ctx, c.GatewayID, c.Generation, c.Cursor, c.Limit, c.ExpectedRoot)
		response.Connector.Inventory, err = &inventory, readErr
	case "reopen":
		state, transitionErr := store.OriginReopenContext(ctx, c.GatewayID, c.RecoveryID, c.Generation, c.CompletenessReceipt, c.ExpectedRoot)
		response.Connector.OriginBarrier, err = connectorview.Barrier(state), transitionErr
	default:
		err = errors.New("unsupported origin operation")
	}
	if err != nil {
		return connectorfailure.Result(response, err)
	}
	return response, 0, nil
}
