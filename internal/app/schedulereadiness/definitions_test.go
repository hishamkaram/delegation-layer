package schedulereadiness

import (
	"context"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	hostprotocol "github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

type schedulerReaderFault struct {
	contract.Store
	err error
}

func (s schedulerReaderFault) ListSchedules(context.Context, contract.SchedulePage) (contract.SchedulePageResult, error) {
	return contract.SchedulePageResult{}, s.err
}

func TestSchedulerReaderKeepsTransientFaultsRetryable(t *testing.T) {
	err := CheckDefinitions(t.Context(), schedulerReaderFault{err: task.ErrLockBusy})
	if !errors.Is(err, task.ErrLockBusy) || errors.Is(err, hostprotocol.ErrIncompatible) {
		t.Fatalf("temporary contention was made permanent: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err = CheckDefinitions(ctx, schedulerReaderFault{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation lost: %v", err)
	}
}
