package queuematch

import (
	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	settlementrecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/maintenance"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

// Require reads the proven receipt only for an ended queue with the expected label.
func Require(label string, queue settlementrecord.MaintenanceQueue, readReceipt func() (contract.ReceiptRecord, error)) error {
	if queue.Label != label {
		return taskfault.ErrIdentityMismatch
	}
	switch queue.State {
	case settlementrecord.MaintenanceQueueAbsent:
		if queue.NumericTaskID != nil {
			return taskfault.ErrIdentityMismatch
		}
	case settlementrecord.MaintenanceQueueEnded:
		// Nonblocking and in the handle's mode: a report proves nothing, and
		// a held journal is reported busy, as every other read here.
		receipt, err := readReceipt()
		if err != nil {
			return err
		}
		if receipt.NumericTaskID == nil || queue.NumericTaskID == nil || *receipt.NumericTaskID != *queue.NumericTaskID || *queue.NumericTaskID < 0 {
			return taskfault.ErrIdentityMismatch
		}
	default:
		return taskfault.ErrIdentityMismatch
	}
	return nil
}
