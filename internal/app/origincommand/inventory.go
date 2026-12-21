package origincommand

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"

	"github.com/hishamkaram/delegation-layer/internal/app/connectorview"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/connectorfacts"
)

func Inventory(ctx context.Context, a commandinput.Values, reader *taskdir.ReadOnlyStore, response controlresponse.Envelope) (controlresponse.Envelope, int, error) {
	response.Connector = &connectorview.Response{ConnectorContextObservation: connectorfacts.ConnectorContextObservation{ContractVersion: 1, RootToken: a.Connector.ExpectedRoot, Features: []string{}}}
	features, err := reader.ConnectorFeaturesContext(ctx)
	if err != nil {
		return connectorfailure.Result(response, err)
	}
	response.Connector.Features = features
	inventory, err := reader.OriginInventoryContext(ctx, a.Connector.GatewayID, a.Connector.Generation, a.Connector.Cursor, a.Connector.Limit, a.Connector.ExpectedRoot)
	response.Connector.Inventory = &inventory
	if err != nil {
		return connectorfailure.Result(response, err)
	}
	return response, 0, nil
}
