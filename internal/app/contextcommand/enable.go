package contextcommand

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Enable(ctx context.Context, a commandinput.Values, store *taskdir.Store, response controlresponse.Envelope) (controlresponse.Envelope, int, error) {
	if err := store.EnableWorkspaceConnectorContext(ctx, a.Connector.OfflineCutoverConfirmed, a.Connector.WorkspaceConstrained, a.NativeAccess.DevicePathEnabled); err != nil {
		return connectorfailure.Result(response, err)
	}
	token, tokenErr := store.RootTokenContext(ctx)
	response.Connector.RootToken = token
	features, err := store.ConnectorFeaturesContext(ctx)
	response.Connector.Features = features
	tokenErr = errors.Join(tokenErr, err)
	if tokenErr != nil {
		return connectorfailure.Result(response, tokenErr)
	}
	return response, 0, nil
}
