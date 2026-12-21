package checkpointcommand

import (
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/app/checkpointview"
	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/task"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	workspaceacknowledgement "github.com/hishamkaram/delegation-layer/internal/workspaces/acknowledgement"
	checkpointdescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description/checkpoint"
	workspacepending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
)

// Command guidance for checkpoint responses. It never replaces a receipt's
// own reason code, which stays inside the projected descriptions.
const (
	Watch                   = "watch_checkpoint"
	StopAndReport           = "stop_and_report"
	checkpointNotAuthorized = "requested_action_not_authorized"
	checkpointRetryPrefix   = "retry_"
	checkpointCreateAction  = "create"
	checkpointRemoveAction  = "remove"
)

var (
	// errCheckpointUnavailable fails a requested creation whose qualified
	// receipt is unavailable. Observing that history is not a failure.
	errCheckpointUnavailable = errors.New("checkpoint is unavailable")
	// errCheckpointRemovalUnavailable fails a requested or selected removal
	// attempt whose qualified receipt is unavailable.
	errCheckpointRemovalUnavailable = errors.New("checkpoint removal attempt is unavailable")
	// errCheckpointUnknownState rejects a described state outside the
	// delivered checkpoint vocabulary instead of guessing its exit.
	errCheckpointUnknownState = fmt.Errorf("%w: unrecognized checkpoint state", task.ErrEvidenceFault)
)

// checkpointFault is every concrete checkpoint failure: exit 1 with the known
// acknowledgements retained and no automatic repetition.
func checkpointFault(response controlresponse.Envelope, checkpoint *checkpointview.Response, err error) Result {
	if checkpoint == nil {
		checkpoint = &checkpointview.Response{}
	}
	checkpoint.NextAction = StopAndReport
	response.Checkpoint = checkpoint
	return failure(response, err, 1)
}

// checkpointAcknowledgement classifies a Begin result. An unauthorized
// pending or busy result is a refusal that borrows no other operation's ID. A
// concrete error fails with the acknowledged IDs kept. An authorized pending
// action has no qualified receipt yet, so it is watched, never observed or
// repeated here. done is false only for an authorized action Begin reported
// complete, whose qualified receipt still chooses the exit. A removal
// acknowledgement also authenticates checkpointID, which Begin loaded.
func checkpointAcknowledgement(response controlresponse.Envelope, action, checkpointID string, ack workspaceacknowledgement.ActionAcknowledgement, actionErr error) (checkpoint *checkpointview.Response, result Result, done bool) {
	if !ack.Authorized() {
		if workspacepending.PendingError(actionErr) {
			response.Checkpoint = &checkpointview.Response{ReasonCode: checkpointNotAuthorized, NextAction: checkpointRetryPrefix + action}
			return nil, Result{Response: response, Code: 3}, true
		}
		if actionErr == nil {
			actionErr = task.ErrEvidenceFault
		}
		return nil, checkpointFault(response, nil, actionErr), true
	}
	checkpoint = &checkpointview.Response{ID: ack.OperationID()}
	if action == checkpointRemoveAction {
		checkpoint = &checkpointview.Response{ID: checkpointID, OperationID: ack.OperationID()}
	}
	response.Checkpoint = checkpoint
	if actionErr != nil && !workspacepending.PendingError(actionErr) {
		return checkpoint, checkpointFault(response, checkpoint, actionErr), true
	}
	if actionErr != nil {
		return checkpoint, pendingCheckpointResult(response), true
	}
	return checkpoint, Result{}, false
}

// checkpointDescriptionResult projects a creation and latest-removal
// observation. A requested creation fails when its qualified receipt is
// unavailable; an observation of that history succeeds and says to stop.
func checkpointDescriptionResult(response controlresponse.Envelope, checkpoint *checkpointview.Response, description checkpointdescription.CheckpointDescription, observeErr error, requested bool) Result {
	if description.ID != "" {
		checkpoint.ID, checkpoint.Current = description.ID, &description
	}
	response.Checkpoint = checkpoint
	if observeErr != nil && !workspacepending.PendingError(observeErr) {
		return checkpointFault(response, checkpoint, observeErr)
	}
	if description.ID == "" {
		return unreadCheckpointResult(response, checkpoint, observeErr)
	}
	creation, removal := checkpointCreationVerdict(description.State), checkpointVerdictSettled
	if description.Removal != nil {
		removal = checkpointRemovalVerdict(description.Removal.State)
	}
	switch {
	case creation == checkpointVerdictUnknown || removal == checkpointVerdictUnknown:
		return checkpointFault(response, checkpoint, errCheckpointUnknownState)
	case creation == checkpointVerdictPending || removal == checkpointVerdictPending:
		return pendingCheckpointResult(response)
	case creation == checkpointVerdictUnavailable && requested:
		return checkpointFault(response, checkpoint, errCheckpointUnavailable)
	case creation == checkpointVerdictUnavailable || removal == checkpointVerdictUnavailable:
		checkpoint.NextAction = StopAndReport
	}
	return Result{Response: response}
}

// checkpointRemovalResult projects one exact removal attempt beside the
// current metadata. Only the selected attempt's qualified state chooses the
// exit; a newer attempt never replaces it. A selected attempt authenticates
// checkpointID; its state is shown only when a receipt or clean absence set it.
func checkpointRemovalResult(response controlresponse.Envelope, checkpoint *checkpointview.Response, checkpointID string, current checkpointdescription.CheckpointDescription, selected *checkpointdescription.CheckpointRemovalDescription, observeErr error) Result {
	if selected != nil {
		checkpoint.ID, checkpoint.OperationID = checkpointID, selected.OperationID
		if selected.State != "" {
			checkpoint.Operation = selected
		}
	}
	if current.ID != "" {
		checkpoint.ID, checkpoint.Current = current.ID, &current
	}
	response.Checkpoint = checkpoint
	if observeErr != nil && !workspacepending.PendingError(observeErr) {
		return checkpointFault(response, checkpoint, observeErr)
	}
	if checkpoint.Operation == nil {
		return unreadCheckpointResult(response, checkpoint, observeErr)
	}
	switch checkpointRemovalVerdict(selected.State) {
	case checkpointVerdictPending:
		return pendingCheckpointResult(response)
	case checkpointVerdictUnavailable:
		return checkpointFault(response, checkpoint, errCheckpointRemovalUnavailable)
	case checkpointVerdictSettled:
		return Result{Response: response}
	case checkpointVerdictUnknown:
	}
	return checkpointFault(response, checkpoint, errCheckpointUnknownState)
}

// unreadCheckpointResult is an observation with no readable state: pending
// only when the whole error is pending, never inferred from absence alone.
func unreadCheckpointResult(response controlresponse.Envelope, checkpoint *checkpointview.Response, observeErr error) Result {
	if observeErr == nil {
		return checkpointFault(response, checkpoint, errCheckpointUnknownState)
	}
	return pendingCheckpointResult(response)
}

func pendingCheckpointResult(response controlresponse.Envelope) Result {
	response.Checkpoint.NextAction = Watch
	return Result{Response: response, Code: 3}
}

// checkpointVerdict classifies one described state for exit selection only.
type checkpointVerdict uint8

const (
	checkpointVerdictPending checkpointVerdict = iota + 1
	checkpointVerdictSettled
	checkpointVerdictUnavailable
	checkpointVerdictUnknown
)

func checkpointCreationVerdict(state string) checkpointVerdict {
	switch state {
	case checkpointdescription.CheckpointPending:
		return checkpointVerdictPending
	case checkpointcontract.CheckpointCheckpointed:
		return checkpointVerdictSettled
	case checkpointcontract.CheckpointUnavailable:
		return checkpointVerdictUnavailable
	default:
		return checkpointVerdictUnknown
	}
}

func checkpointRemovalVerdict(state string) checkpointVerdict {
	switch state {
	case checkpointdescription.CheckpointPending:
		return checkpointVerdictPending
	case checkpointcontract.CheckpointRemoved, checkpointcontract.CheckpointNothingToRemove:
		return checkpointVerdictSettled
	case checkpointcontract.CheckpointUnavailable:
		return checkpointVerdictUnavailable
	default:
		return checkpointVerdictUnknown
	}
}

// Result describes the public checkpoint decision after resources have closed.
type Result struct {
	Response controlresponse.Envelope
	Err      error
	Code     int
}

func failure(response controlresponse.Envelope, err error, code int) Result {
	commandfailure.Set(&response, err)
	return Result{Response: response, Err: err, Code: code}
}
