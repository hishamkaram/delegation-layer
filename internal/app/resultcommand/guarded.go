package resultcommand

import (
	"context"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorrequest"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"

	"github.com/hishamkaram/delegation-layer/internal/app/controlinput"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Guarded(ctx context.Context, a commandinput.Values, origin *taskorigin.GatewayOrigin, input io.Reader, reader *taskdir.ReadOnlyStore, response controlresponse.Envelope) (controlresponse.Envelope, int, error) {
	receipt, err := reader.ReadConnectorReceiptContext(ctx, a.TaskID)
	if err != nil {
		return connectorfailure.Result(response, err)
	}
	if err = connectorrequest.Match(a, origin, *receipt); err != nil {
		return connectorfailure.Result(response, err)
	}
	var expected taskpayload.PayloadDescriptor
	if err = controlinput.ReadJSON(ctx, a.Connector.DescriptorFile, input, &expected); err != nil {
		return connectorfailure.Result(response, err)
	}
	outcome, err := reader.ReadCommittedResultOutcomeContext(ctx, a.TaskID)
	if err != nil {
		return connectorfailure.Result(response, err)
	}
	if outcome.Payload != expected {
		return connectorfailure.Result(response, task.ErrRequestConflict)
	}

	observed, err := readRange(ctx, a, reader, expected)
	if err != nil {
		return connectorfailure.Result(response, err)
	}

	response.Connector.Receipt, response.Connector.ResultRange = receipt, observed
	response.Publication = task.PublicationCommitted.String()
	response.Outcome = outcome
	return response, 0, nil
}
