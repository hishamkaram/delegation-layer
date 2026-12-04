package taskread_test

import (
	"context"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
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

func TestTaskReadJoinedTypedBusyAndConcreteFaultKeepsWholeCause(t *testing.T) {
	busy := taskread.Classify("observe", task.ErrLockBusy)
	joined := errors.Join(busy, task.ErrEvidenceFault)
	failure := taskread.Classify("observe", joined)
	if failure.Code != taskread.EvidenceInvalid || failure.NextAction != "stop_and_report" || !errors.Is(failure, task.ErrEvidenceFault) || !errors.Is(failure, task.ErrLockBusy) {
		t.Fatalf("joined concrete fault was hidden by a typed pending error: %+v", failure)
	}
}
