package interactioncommand

import (
	"context"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/interactioninput"
	"github.com/hishamkaram/delegation-layer/internal/app/interactionview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson/gatewayinteraction"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"

	"github.com/hishamkaram/delegation-layer/internal/app/connectorrequest"

	"github.com/hishamkaram/delegation-layer/internal/app/nativeview"

	"github.com/hishamkaram/delegation-layer/internal/app/taskview"

	"github.com/hishamkaram/delegation-layer/internal/app/tasktarget"

	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/askedquestion"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/author"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/collectionwait"
)

func Run(ctx context.Context, a commandinput.Values, origin *taskorigin.GatewayOrigin, open func(context.Context, string, bool) (*taskdir.Store, error)) (result controlresponse.Envelope, exitCode int, resultErr error) {
	response := controlresponse.New(a.Command)
	root, err := statepath.ResolveRoot(a.Root)
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	store, err := open(ctx, root, false)
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	defer func() {
		result, exitCode, resultErr = commandfailure.AfterClose(result, exitCode, resultErr, store.Close())
	}()
	td, err := store.OpenTask(a.TaskID)
	if err != nil {
		return commandfailure.Result(response, tasktarget.LocalError(ctx, store, a.TaskID, a.Command, err), 1)
	}
	defer func() {
		result, exitCode, resultErr = commandfailure.AfterClose(result, exitCode, resultErr, td.Close())
	}()
	guard, err := connectorrequest.Borrow(ctx, a, origin, store, td)
	if err != nil {
		return nativeview.Failure(response, err)
	}
	if guard != nil {
		defer func() {
			if guardErr := guard.Validate(ctx); guardErr != nil {
				nativeview.Clear(&result)
				result, exitCode, resultErr = commandfailure.AfterClose(result, exitCode, resultErr, guardErr)
			}
		}()
	}
	response.RootID, response.TaskID = store.RootID, a.TaskID
	surface, gateway := author.CLI, origin != nil || a.Connector.HasGuards()
	if gateway {
		surface = author.Gateway
	}
	var message taskinteraction.InteractionMessage
	if a.Command != "events" {
		// An unusable input file says nothing about the task, so its error is
		// returned before any failure is read as one of the task.
		if message, err = interactioninput.Read(a, surface); err != nil {
			response.Failure = nativeview.UnusableInput(err)
			return commandfailure.Result(response, err, 2)
		}
	}
	defer func() {
		// A task retired while its interaction was read is reported as pruned.
		if classified, changed := tasktarget.Failure(ctx, store, a.TaskID, resultErr); changed {
			resultErr = classified
			result.SetError(classified)
		}
	}()
	if a.Command == "events" {
		return observeInteractionContext(ctx, a, td, response)
	}
	receipt, err := td.SubmitInteractionContext(ctx, message, admission(gateway, a.QuestionSequence))
	interactionview.FillSubmission(&response, receipt, err)
	if err != nil {
		return commandfailure.Result(response, err, 2)
	}
	if err = taskview.FillInteraction(&response, td); err != nil {
		return commandfailure.Result(response, err, 1)
	}
	return response, 0, nil
}

// admission combines what refuses a message before it is saved.
func admission(gateway bool, question uint64) taskdir.AdmissionCheck {
	asked := askedquestion.Check(question)
	return func(message taskinteraction.InteractionMessage, state taskinteraction.InteractionState) error {
		if err := asked(message, state); err != nil || !gateway {
			return err
		}
		return gatewayinteraction.CheckReply(message, state)
	}
}

func observeInteractionContext(ctx context.Context, a commandinput.Values, td *taskdir.TaskDir, response controlresponse.Envelope) (controlresponse.Envelope, int, error) {
	deadline := time.Now().Add(a.Watch)
	for {
		if err := taskview.FillInteraction(&response, td); err != nil {
			return commandfailure.Result(response, err, 1)
		}
		if response.Interaction == nil {
			return commandfailure.Result(response, taskinteraction.ErrInteractionUnavailable, 2)
		}
		events, cursor, err := td.InteractionEvents(a.After)
		if err != nil {
			return commandfailure.Result(response, err, 1)
		}
		response.Events, response.Cursor = events, &cursor
		if len(events) > 0 || response.Interaction.Closed {
			return response, 0, nil
		}
		if collectionwait.Expired(a.Watch, deadline) || !waitForInteraction(ctx, deadline) {
			response.Pending = &controlresponse.Pending{Kind: "interaction"}
			return response, 3, nil
		}
	}
}

func waitForInteraction(ctx context.Context, deadline time.Time) bool {
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return false
	}
	timer := time.NewTimer(min(remaining, 100*time.Millisecond))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
