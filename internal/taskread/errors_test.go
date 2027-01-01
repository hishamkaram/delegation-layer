package taskread_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/commandstatus"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/askedquestion"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/author"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/choice"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/dismissal"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/selection"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/logrange"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/targetabsence"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
)

func TestTaskReadConcreteFaultCannotBecomeRetryablePending(t *testing.T) {
	for _, err := range []error{errors.Join(context.DeadlineExceeded, task.ErrEvidenceFault), errors.Join(task.ErrLockBusy, task.ErrEvidenceFault), errors.New("unrecognized transport error")} {
		failure := taskread.Classify("observe", err)
		if failure.NextAction != "stop_and_report" || !errors.Is(failure, err) {
			t.Fatalf("concrete fault gained retry permission or lost cause: %+v", failure)
		}
	}
}

type readCleanupError struct{ cause error }

func (e readCleanupError) Error() string               { return "fixture cleanup failure" }
func (e readCleanupError) Unwrap() error               { return e.cause }
func (readCleanupError) RetainedStore() *taskdir.Store { return nil }

func TestTaskReadQueueDeadlineRequiresPureObservationCauses(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
		code taskread.Code
		next string
	}{
		{"pending", queueprotocol.ErrInFlight, taskread.ObservationTimeout, "retry_later"},
		{"deadline", context.DeadlineExceeded, taskread.ObservationTimeout, "retry_later"},
		{"expired unknown pending", errors.Join(queueprotocol.ErrUnknown, queueprotocol.ErrInFlight, context.DeadlineExceeded), taskread.ObservationTimeout, "retry_later"},
		{"unknown", queueprotocol.ErrUnknown, taskread.ObservationFailed, "stop_and_report"},
		{"unknown pending without deadline", errors.Join(queueprotocol.ErrUnknown, queueprotocol.ErrInFlight), taskread.ObservationFailed, "stop_and_report"},
		{"expired lock wait", fmt.Errorf("%w: %w", task.ErrLockBusy, context.DeadlineExceeded), taskread.ControlBusy, "retry_later"},
		{"expired lock wait beside a fault", errors.Join(task.ErrLockBusy, context.DeadlineExceeded, os.ErrPermission), taskread.ObservationFailed, "stop_and_report"},
		{"joined permission", errors.Join(queueprotocol.ErrUnknown, context.DeadlineExceeded, os.ErrPermission), taskread.ObservationFailed, "stop_and_report"},
		{"joined operational", errors.Join(queueprotocol.ErrUnknown, context.DeadlineExceeded, commandstatus.ErrStatusOperational), taskread.ObservationFailed, "stop_and_report"},
		{"typed cleanup", readCleanupError{cause: errors.Join(queueprotocol.ErrUnknown, context.DeadlineExceeded)}, taskread.ObservationFailed, "stop_and_report"},
		{"typed timeout with cleanup", errors.Join(taskread.Failure(taskread.ObservationTimeout, "queue", context.DeadlineExceeded), readCleanupError{cause: context.DeadlineExceeded}), taskread.ObservationFailed, "stop_and_report"},
		{"typed mixed", errors.Join(taskread.Failure(taskread.ObservationTimeout, "queue", context.DeadlineExceeded), queueprotocol.ErrUnknown, os.ErrPermission), taskread.ObservationFailed, "stop_and_report"},
	} {
		t.Run(test.name, func(t *testing.T) {
			failure := taskread.Classify("observe", test.err)
			if failure.Code != test.code || failure.NextAction != test.next || !errors.Is(failure, test.err) {
				t.Fatalf("queue error lost whole-cause classification: got %+v; wanted %s/%s", failure, test.code, test.next)
			}
		})
	}
}

func TestTaskReadJoinedTypedBusyAndConcreteFaultKeepsWholeCause(t *testing.T) {
	busy := taskread.Classify("observe", task.ErrLockBusy)
	joined := errors.Join(busy, task.ErrEvidenceFault)
	failure := taskread.Classify("observe", joined)
	if failure.Code != taskread.EvidenceInvalid || failure.NextAction != "stop_and_report" || !errors.Is(failure, task.ErrEvidenceFault) || !errors.Is(failure, task.ErrLockBusy) {
		t.Fatalf("joined concrete fault was hidden by a typed pending error: %+v", failure)
	}
}

// A failed durability proof decides no evidence, identity or absence class:
// the record it read was never proven, so the read reports an observation
// failure. The same causes alone keep their classes.
func TestTaskReadFailedProofDecidesNoEvidenceClass(t *testing.T) {
	proofFailure := errors.Join(prooferr.ErrUncertainDurability, errors.New("injected barrier failure"))
	for _, test := range []struct {
		stage  string
		cause  error
		proven taskread.Code
	}{
		{"evidence", task.ErrEvidenceFault, taskread.EvidenceInvalid},
		{"guard", taskfault.ErrIdentityMismatch, taskread.RootMismatch},
		{"observe", taskfault.ErrIdentityMismatch, taskread.EvidenceInvalid},
		{"task", os.ErrNotExist, taskread.TaskNotFound},
		{"evidence", errors.New("unrecognized read failure"), taskread.EvidenceInvalid},
	} {
		if failure := taskread.Classify(test.stage, test.cause); failure.Code != test.proven {
			t.Fatalf("proven %v at %s = %s, want %s", test.cause, test.stage, failure.Code, test.proven)
		}
		unproven := errors.Join(test.cause, proofFailure)
		if failure := taskread.Classify(test.stage, unproven); failure.Code != taskread.ObservationFailed || !errors.Is(failure, prooferr.ErrUncertainDurability) {
			t.Fatalf("unproven %v at %s = %+v, want %s", test.cause, test.stage, failure, taskread.ObservationFailed)
		}
	}
}

func TestAnsweredRequestNamesItsWinnerOnlyWithoutAnotherFault(t *testing.T) {
	lost := &taskinteraction.ReplyConflictError{RequestID: "question", WinnerMessageID: "winner"}
	if got := taskread.Classify("observe", lost); got.Code != taskread.InteractionConflict || got.ReasonCode != taskread.RequestAlreadyAnswered || got.WinnerMessageID != "winner" {
		t.Fatalf("lost reply = %+v", got)
	}
	if got := taskread.Classify("observe", errors.Join(lost, errors.New("close failed"))); got.Code != taskread.ObservationFailed || got.WinnerMessageID != "" {
		t.Fatalf("lost reply beside another fault = %+v", got)
	}
}

func TestInteractionRefusalNeverHidesAnotherFault(t *testing.T) {
	for _, refusal := range []struct {
		err          error
		code         taskread.Code
		reason, next string
	}{
		{taskinteraction.ErrInteractionUnavailable, taskread.InteractionUnavailable, "", "stop_and_report"},
		{&taskinteraction.UnavailableError{Reason: taskinteraction.NotInteractive}, taskread.InteractionUnavailable, "task_not_interactive", "stop_and_report"},
		{&taskinteraction.UnavailableError{Reason: taskinteraction.NotStarted}, taskread.InteractionUnavailable, "task_not_started", "retry_later"},
		{&taskinteraction.UnavailableError{Reason: taskinteraction.NotReady}, taskread.InteractionUnavailable, "interaction_not_ready", "retry_later"},
		{&taskinteraction.UnavailableError{Reason: taskinteraction.ClarificationUnsupported}, taskread.InteractionUnavailable, "clarification_unsupported", "stop_and_report"},
		{&taskinteraction.UnavailableError{Reason: taskinteraction.SteeringUnsupported}, taskread.InteractionUnavailable, "steering_unsupported", "stop_and_report"},
		{&taskinteraction.TooLargeError{Limit: 1}, taskread.InteractionRequestInvalid, "message_too_large", "correct_request"},
		{taskinteraction.ErrInteractionClosed, taskread.InteractionClosed, "", "stop_and_report"},
		{taskinteraction.ErrInteractionRequest, taskread.InteractionRequestInvalid, "", "stop_and_report"},
		{fmt.Errorf("%w: %w", taskinteraction.ErrInteractionRequest, choice.ErrValuesNotShown), taskread.InteractionRequestInvalid, "option_values_not_shown", "stop_and_report"},
		{fmt.Errorf("%w: %w", taskinteraction.ErrInteractionRequest, choice.ErrLabel), taskread.InteractionRequestInvalid, "answer_is_option_label", "correct_request"},
		{fmt.Errorf("%w: %w", taskinteraction.ErrInteractionRequest, selection.ErrMismatch), taskread.InteractionRequestInvalid, "answers_do_not_match", "correct_request"},
		{fmt.Errorf("%w: %w", taskinteraction.ErrInteractionRequest, dismissal.ErrNotDismissible), taskread.InteractionRequestInvalid, "question_needs_answer", "correct_request"},
		{&askedquestion.ReplacedError{}, taskread.InteractionRequestInvalid, "question_replaced", "correct_request"},
		{fmt.Errorf("%w: %w", taskinteraction.ErrInteractionRequest, dismissal.ErrInvalid), taskread.InteractionRequestInvalid, "", "stop_and_report"},
		{fmt.Errorf("%w: %w", taskinteraction.ErrInteractionRequest, author.ErrInvalid), taskread.InteractionRequestInvalid, "", "stop_and_report"},
	} {
		if got := taskread.Classify("observe", refusal.err); got.Code != refusal.code || got.ReasonCode != refusal.reason || got.NextAction != refusal.next {
			t.Errorf("%v = %+v", refusal.err, got)
		}
		if got := taskread.Classify("observe", errors.Join(refusal.err, os.ErrPermission)); got.Code != taskread.ObservationFailed || got.ReasonCode != "" {
			t.Errorf("%v beside a storage fault = %+v", refusal.err, got)
		}
	}
}

// A text states a cause only where the cause's owner said so. Where several
// owners share a code, it says what the code alone proves.
func TestTheTextNamesACauseOnlyWhenItsOwnerDid(t *testing.T) {
	path := &fs.PathError{Op: "open", Path: "/private/x", Err: syscall.EACCES}
	for name, test := range map[string]struct {
		stage string
		err   error
		code  taskread.Code
		want  string
	}{
		"unknown fault":                {"observe", errors.New("unknown"), taskread.ObservationFailed, "a reason that this result does not name"},
		"question asked again":         {"observe", &askedquestion.ReplacedError{}, taskread.InteractionRequestInvalid, "not the one that this reply names"},
		"unsure durability":            {"observe", errors.Join(prooferr.ErrUncertainDurability, path), taskread.ObservationFailed, "a reason that this result does not name"},
		"absence beside a fault":       {"observe", errors.Join(fs.ErrNotExist, errors.New("close")), taskread.ObservationFailed, "a reason that this result does not name"},
		"absence":                      {"observe", fmt.Errorf("read: %w", fs.ErrNotExist), taskread.ObservationFailed, "does not exist. Check --root and every ID"},
		"access denied":                {"observe", path, taskread.ObservationFailed, "The operating system refused or failed"},
		"saved task differs":           {"observe", task.ErrRequestConflict, taskread.ObservationFailed, "does not match the values given"},
		"missing workspace":            {"observe", &controlfact.ControlFactError{ReasonCode: targetabsence.WorkspaceNotFound, Message: "no workspace with ID x", Cause: fs.ErrNotExist}, taskread.ObservationFailed, "no workspace with ID x"},
		"damage of an unnamed record":  {"scheduler", task.ErrEvidenceFault, taskread.EvidenceInvalid, "Saved records that this command needs"},
		"another identity":             {"observe", taskfault.ErrIdentityMismatch, taskread.EvidenceInvalid, "The identity of a record, folder or state root"},
		"another identity at guard":    {"guard", taskfault.ErrIdentityMismatch, taskread.RootMismatch, "The identity of a record, folder or state root"},
		"another root":                 {"observe", &taskdir.RootTokenMismatchError{}, taskread.EvidenceInvalid, "not the one that --expected-root names"},
		"another root at guard":        {"guard", &taskdir.RootTokenMismatchError{}, taskread.RootMismatch, "not the one that --expected-root names"},
		"another root beside a fault":  {"observe", errors.Join(&taskdir.RootTokenMismatchError{}, path), taskread.EvidenceInvalid, "Saved records that this command needs"},
		"time limit":                   {"observe", context.DeadlineExceeded, taskread.ObservationTimeout, "reached its time limit"},
		"slow supervisor":              {"observe", errors.Join(queueprotocol.ErrUnknown, context.DeadlineExceeded), taskread.ObservationTimeout, "task supervisor did not answer"},
		"held lock":                    {"observe", task.ErrLockBusy, taskread.ControlBusy, "Another Delegate process holds a lock"},
		"cancelled":                    {"observe", context.Canceled, taskread.Cancelled, "The command was cancelled"},
		"newer records":                {"observe", taskfault.ErrUnsupportedSchema, taskread.UnsupportedFeature, "format that this Delegate does not support"},
		"missing connector feature":    {"observe", taskdir.ErrConnectorDisabled, taskread.UnsupportedFeature, "does not have the connector contract"},
		"no connector beside a fault":  {"observe", errors.Join(taskdir.ErrConnectorDisabled, errors.New("close")), taskread.UnsupportedFeature, "format that this Delegate does not support"},
		"answered request":             {"observe", &taskinteraction.ReplyConflictError{RequestID: "q", WinnerMessageID: "w"}, taskread.InteractionConflict, "Another reply already answered"},
		"reused message ID":            {"observe", &taskinteraction.MessageReusedError{MessageID: "m"}, taskread.InteractionConflict, "This message ID already belongs to"},
		"other conflict":               {"observe", taskinteraction.ErrInteractionConflict, taskread.InteractionConflict, "conflicts with what the task already recorded"},
		"refused message":              {"observe", taskinteraction.ErrInteractionRequest, taskread.InteractionRequestInvalid, "did not accept the message as written"},
		"event cursor past the end":    {"observe", &taskinteraction.CursorPastEndError{Last: 1}, taskread.InteractionRequestInvalid, "past the last saved event"},
		"no interaction":               {"observe", taskinteraction.ErrInteractionUnavailable, taskread.InteractionUnavailable, "no interaction that this command can use"},
		"ended interaction":            {"observe", taskinteraction.ErrInteractionClosed, taskread.InteractionClosed, "its interaction has ended"},
		"shorter log without a cursor": {"observe", logrange.ErrTruncated, taskread.LogTruncated, "shorter than this read expects"},
	} {
		t.Run(name, func(t *testing.T) {
			failure := taskread.Classify(test.stage, test.err)
			if failure.Code != test.code || !strings.Contains(failure.Error(), test.want) || strings.Contains(failure.Error(), path.Path) || !errors.Is(failure, test.err) {
				t.Fatalf("%s: %q", failure.Code, failure.Error())
			}
		})
	}
}
