package taskread_test

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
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
		{"pending", pueue.ErrInFlight, taskread.ObservationTimeout, "retry_later"},
		{"deadline", context.DeadlineExceeded, taskread.ObservationTimeout, "retry_later"},
		{"expired unknown pending", errors.Join(pueue.ErrUnknown, pueue.ErrInFlight, context.DeadlineExceeded), taskread.ObservationTimeout, "retry_later"},
		{"unknown", pueue.ErrUnknown, taskread.ObservationFailed, "stop_and_report"},
		{"unknown pending without deadline", errors.Join(pueue.ErrUnknown, pueue.ErrInFlight), taskread.ObservationFailed, "stop_and_report"},
		{"joined permission", errors.Join(pueue.ErrUnknown, context.DeadlineExceeded, os.ErrPermission), taskread.ObservationFailed, "stop_and_report"},
		{"joined operational", errors.Join(pueue.ErrUnknown, context.DeadlineExceeded, pueue.ErrStatusOperational), taskread.ObservationFailed, "stop_and_report"},
		{"typed cleanup", readCleanupError{cause: errors.Join(pueue.ErrUnknown, context.DeadlineExceeded)}, taskread.ObservationFailed, "stop_and_report"},
		{"typed timeout with cleanup", errors.Join(taskread.Failure(taskread.ObservationTimeout, "queue", context.DeadlineExceeded), readCleanupError{cause: context.DeadlineExceeded}), taskread.ObservationFailed, "stop_and_report"},
		{"typed mixed", errors.Join(taskread.Failure(taskread.ObservationTimeout, "queue", context.DeadlineExceeded), pueue.ErrUnknown, os.ErrPermission), taskread.ObservationFailed, "stop_and_report"},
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
