package resultcommand

import (
	"context"
	"errors"
	"io"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	resultargs "github.com/hishamkaram/delegation-layer/internal/app/commandparser/connector/result"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"

	"github.com/hishamkaram/delegation-layer/internal/app/exitcode"
	"github.com/hishamkaram/delegation-layer/internal/app/failureview"
	"github.com/hishamkaram/delegation-layer/internal/app/nativeview"
	"github.com/hishamkaram/delegation-layer/internal/app/tasktarget"

	"github.com/hishamkaram/delegation-layer/internal/resultread"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Saved output belongs to the caller; canonical task state is only observed.
func Save(ctx context.Context, a commandinput.Values, input io.Reader, registry func() predicate.Registry, response controlresponse.Envelope) (result controlresponse.Envelope, exitCode int, resultErr error) {
	if err := resultargs.Validate(a.Connector); err != nil {
		return commandfailure.Result(response, err, 2)
	}
	root, err := statepath.ResolveRoot(a.Root)
	if err != nil {
		return SaveFailure(response, err)
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, registry())
	if err != nil {
		return SaveFailure(response, err)
	}
	defer func() {
		result, exitCode, resultErr = commandfailure.AfterClose(result, exitCode, resultErr, reader.Close())
		if resultErr != nil && result.Saved != nil {
			result, exitCode, resultErr = SaveFailure(result, resultErr)
		}
	}()
	response.RootID, response.TaskID = reader.RootID(), a.TaskID
	outcome, err := ordinaryResultOutcome(ctx, a, input, reader)
	if err != nil {
		response.Failure = nativeview.UnusableInput(err)
		return SaveFailure(response, err)
	}
	source, err := reader.OpenTaskPayload(ctx, a.TaskID, outcome.Payload)
	if err != nil {
		return SaveFailure(response, err)
	}
	response.Saved, err = resultread.Save(ctx, root, a.Connector.OutputFile, outcome.Payload, source)
	if response.Saved != nil {
		response.Publication = task.PublicationCommitted.String()
	}
	if err != nil {
		return SaveFailure(response, err)
	}
	return response, 0, nil
}

func SaveFailure(response controlresponse.Envelope, err error) (controlresponse.Envelope, int, error) {
	result, exitCode, cause := commandfailure.Result(response, tasktarget.ReadError(response.TaskID, err), exitcode.Classify(err, 1))
	code, stage := "", "publish-result"
	switch {
	case response.Saved != nil:
		code = "result_saved_cleanup_incomplete"
	case errors.Is(err, context.DeadlineExceeded):
		code, stage = "result_verification_timeout", "verify-result"
	case errors.Is(err, os.ErrExist):
		code = "result_destination_exists"
	}
	if code != "" {
		exitCode = 1
		result.Failure = &failureview.Failure{Code: code, Stage: stage, NextAction: "stop_and_report"}
	}
	return result, exitCode, cause
}
