package contextinitialize

import (
	"context"
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorview"
	"github.com/hishamkaram/delegation-layer/internal/app/failureview"
	"github.com/hishamkaram/delegation-layer/internal/app/observationclose"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/connectorfacts"
)

func Run(ctx context.Context, a commandinput.Values, registry func() predicate.Registry) (result controlresponse.Envelope, code int, cause error) {
	response := controlresponse.New("context")
	store, err := taskdir.InitializeConnectorStoreContext(ctx, a.Root, registry(), a.Connector.WorkspaceConstrained, a.NativeAccess.DevicePathEnabled)
	if err != nil {
		result, code, cause = connectorfailure.Result(response, err)
		if errors.Is(err, os.ErrExist) {
			result.Failure = &failureview.Failure{Code: "root_exists", Stage: "context-initialize", NextAction: "inspect_existing_root"}
		}
		return result, code, cause
	}
	defer func() {
		result, code, cause = observationclose.Store(result, code, cause, store)
	}()
	response.RootID = store.RootID
	token, err := store.RootTokenContext(ctx)
	if err != nil {
		return connectorfailure.Result(response, err)
	}
	features, err := store.ConnectorFeaturesContext(ctx)
	if err != nil {
		return connectorfailure.Result(response, err)
	}
	response.Connector = &connectorview.Response{ConnectorContextObservation: connectorfacts.ConnectorContextObservation{ContractVersion: 1, RootToken: token, Features: features}}
	return response, 0, nil
}
