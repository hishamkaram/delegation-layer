package taskread

import (
	"errors"
	"io/fs"
	"syscall"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/targetabsence"
)

const (
	rootTokenMismatch    = "The selected state root is not the one that --expected-root names. Check --root, or run delegate context inspect --json for the current token."
	messageReused        = "This message ID already belongs to a message with other content. Send this one with a new ID."
	eventCursorPastEnd   = "The event cursor is past the last saved event. Read the events again from an earlier cursor, or without --after."
	supervisorTooSlow    = "The task supervisor did not answer in time. Run the same command again later."
	savedTaskDiffers     = "The saved task does not match the values given with this command. Check the task ID, the --expected values and the origin or descriptor file."
	neededEntryAbsent    = "A file, folder or record that this command needs does not exist. Check --root and every ID and path that the command names."
	systemRefused        = "The operating system refused or failed a file operation that this command needs. Check the permissions and disk of the state root and of every path that the command names, then report this failure."
	taskRecordsDamaged   = "The task exists, but its saved records are missing, changed or contradict each other. Keep them and report this failure."
	taskRecordsUnreached = "Delegate could not read the saved records. Check the permissions and disk of the state root, then report this failure."
)

// explainCause replaces a code's text where the owner of the cause said more
// than the code. Every text needs the whole error, so a fault beside the cause
// leaves the code's own text.
func explainCause(result *Error) {
	if result.Message == "" && reasonMessages[result.ReasonCode] == "" {
		result.Message = causeMessage(result.Code, result.cause)
	}
}

func causeMessage(code Code, err error) string {
	var reused *taskinteraction.MessageReusedError
	var pastEnd *taskinteraction.CursorPastEndError
	switch code {
	case RootMismatch, EvidenceInvalid:
		return identityMessage(err)
	case InteractionConflict:
		if errors.As(err, &reused) {
			return messageReused
		}
	case InteractionRequestInvalid:
		if errors.As(err, &pastEnd) {
			return eventCursorPastEnd
		}
	case ObservationTimeout:
		if errors.Is(err, queueprotocol.ErrInFlight) || errors.Is(err, queueprotocol.ErrUnknown) {
			return supervisorTooSlow
		}
	case ObservationFailed:
		return operationMessage(err)
	case InvalidRequest, TaskNotFound, TaskPruned, SupervisorUnavailable, ControlBusy, UnsupportedFeature, InteractionUnavailable, InteractionClosed, LogObjectReplaced, LogTruncated, InvalidCursor, ResultUnavailable, Cancelled:
	}
	return ""
}

func identityMessage(err error) string {
	var root *taskdir.RootTokenMismatchError
	if errors.As(err, &root) && prooferr.Explains(root, err) {
		return rootTokenMismatch
	}
	if prooferr.Explains(taskfault.ErrIdentityMismatch, err) {
		return publicMessages[RootMismatch]
	}
	return ""
}

func operationMessage(err error) string {
	if missing := targetabsence.Of(err); missing != nil {
		return missing.Error()
	}
	switch {
	case prooferr.Explains(task.ErrRequestConflict, err):
		return savedTaskDiffers
	case task.RecordAbsent(err):
		return neededEntryAbsent
	case systemFault(err):
		return systemRefused
	default:
		return ""
	}
}

// taskEvidenceFailure classifies a failed read of an existing task's own records.
func taskEvidenceFailure(err error) *Error {
	result := Classify("evidence", err)
	switch {
	case result.Code != EvidenceInvalid || result.Message != "":
	case systemFault(err):
		result.Message = taskRecordsUnreached
	default:
		result.Message = taskRecordsDamaged
	}
	return result
}

// systemFault reports an error made only of refusals by the operating system.
func systemFault(err error) bool {
	return prooferr.AllErrorCauses(err, func(cause error) bool {
		var number syscall.Errno
		return errors.As(cause, &number) || errors.Is(cause, fs.ErrPermission)
	})
}
