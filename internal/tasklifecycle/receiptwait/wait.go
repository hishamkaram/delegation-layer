package receiptwait

import (
	"context"
	"fmt"
	"time"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorreceipt"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func WaitRunnerSupervisorReceipt(parent context.Context, td *taskdir.TaskDir, timeout time.Duration) (*supervisorreceipt.SupervisorReceipt, error) {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	for {
		// The receipt can arrive after startup's initial durable inspection.
		receipt, err := td.ReadDurableSupervisorReceipt()
		if err == nil {
			return receipt, nil
		}
		if !task.RecordAbsent(err) {
			return nil, err
		}
		timer := time.NewTimer(RunnerReceiptPollInterval)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			return nil, fmt.Errorf("%w: supervisor receipt unavailable: %w", queueprotocol.ErrUnknown, ctx.Err())
		case <-timer.C:
		}
	}
}
