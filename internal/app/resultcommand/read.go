package resultcommand

import (
	"context"
	"errors"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"

	"github.com/hishamkaram/delegation-layer/internal/app/controlinput"
	"github.com/hishamkaram/delegation-layer/internal/app/exitcode"
	"github.com/hishamkaram/delegation-layer/internal/app/nativeview"
	"github.com/hishamkaram/delegation-layer/internal/app/tasktarget"

	"github.com/hishamkaram/delegation-layer/internal/resultread"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// taskdir owns request identity and committed evidence. This ordinary view only
// projects a verified page and never borrows connector authority or repairs state.
func Read(ctx context.Context, a commandinput.Values, input io.Reader, registry func() predicate.Registry, response controlresponse.Envelope) (result controlresponse.Envelope, exitCode int, resultErr error) {
	root, err := statepath.ResolveRoot(a.Root)
	if err != nil {
		return commandfailure.Result(response, err, exitcode.Classify(err, 1))
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, registry())
	if err != nil {
		return commandfailure.Result(response, err, exitcode.Classify(err, 1))
	}
	defer func() {
		result, exitCode, resultErr = commandfailure.AfterClose(result, exitCode, resultErr, reader.Close())
		if resultErr != nil || exitCode != 0 {
			result.ResultRange = nil
		}
	}()
	response.RootID, response.TaskID = reader.RootID(), a.TaskID
	outcome, err := ordinaryResultOutcome(ctx, a, input, reader)
	if err != nil {
		response.Failure = nativeview.UnusableInput(err)
		return commandfailure.Result(response, tasktarget.ReadError(a.TaskID, err), exitcode.Classify(err, 1))
	}
	observed, err := readRange(ctx, a, reader, outcome.Payload)
	if err != nil {
		return commandfailure.Result(response, tasktarget.ReadError(a.TaskID, err), exitcode.Classify(err, 1))
	}
	response.ResultRange, response.Outcome = observed, outcome
	response.Publication = task.PublicationCommitted.String()
	return response, 0, nil
}

func readRange(ctx context.Context, a commandinput.Values, reader *taskdir.ReadOnlyStore, expected taskpayload.PayloadDescriptor) (*resultread.Range, error) {
	file, err := reader.OpenTaskPayload(ctx, a.TaskID, expected)
	if err != nil {
		return nil, err
	}
	observed, readErr := resultread.Read(ctx, file, expected, a.Connector.Offset, a.Connector.ResultLimit)
	if err = errors.Join(readErr, file.Close()); err != nil {
		return nil, err
	}
	return &observed, nil
}

func ordinaryResultOutcome(ctx context.Context, a commandinput.Values, input io.Reader, reader *taskdir.ReadOnlyStore) (*taskoutcome.OutcomeRecord, error) {
	var expected taskpayload.PayloadDescriptor
	if err := controlinput.ReadJSON(ctx, a.Connector.DescriptorFile, input, &expected); err != nil {
		return nil, err
	}
	outcome, err := reader.ReadOrdinaryCommittedResultOutcomeContext(ctx, a.TaskID)
	if err != nil {
		return nil, err
	}
	if outcome.Payload != expected {
		return nil, task.ErrRequestConflict
	}
	return outcome, nil
}
