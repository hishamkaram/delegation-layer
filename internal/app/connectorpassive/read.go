package connectorpassive

import (
	"context"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorread"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorview"
	"github.com/hishamkaram/delegation-layer/internal/app/nativeview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/resultcommand"
	"github.com/hishamkaram/delegation-layer/internal/app/taskreadcommand"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type Runtime struct {
	Input io.Reader
	Tasks func() taskreadcommand.Runtime
}

func (runtime Runtime) Read(ctx context.Context, a commandinput.Values, origin *taskorigin.GatewayOrigin, reader *taskdir.ReadOnlyStore, response controlresponse.Envelope) (result controlresponse.Envelope, code int, cause error) {
	guard, err := reader.BorrowConnectorControlSelectionContext(ctx, a.Connector.ExpectedRoot, a.Connector.ExpectedProject, a.Connector.ExpectedProjectSHA256)
	if err != nil {
		return connectorfailure.Result(response, err)
	}
	response.Connector = connectorview.Selected(a.Connector.ExpectedRoot, a.Connector.ExpectedProject)
	features, err := reader.ConnectorFeaturesContext(ctx)
	if err != nil {
		return connectorfailure.Result(response, err)
	}
	response.Connector.Features = features
	response.TaskID = a.TaskID
	if a.Command == "result" {
		result, code, cause = resultcommand.Guarded(ctx, a, origin, runtime.Input, reader, response)
	} else {
		result, code, err = connectorread.Resolve(ctx, a, origin, reader, response)
		if err != nil {
			result, code, cause = connectorfailure.Result(result, err)
		} else if a.Connector.ObserveOnly || a.Command == "events" || a.Command == "logs" {
			result, code, cause = runtime.Tasks().Guarded(ctx, a, reader, result)
		}
	}
	if validationErr := guard.Validate(ctx); validationErr != nil {
		nativeview.Clear(&result)
		return connectorfailure.AfterClose(result, code, cause, validationErr)
	}
	return result, code, cause
}
