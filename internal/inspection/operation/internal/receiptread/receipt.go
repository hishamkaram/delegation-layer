package receiptread

import (
	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/admissionread"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/receiptrecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Read reads and validates the saved numeric target. Under an acting
// handle the transaction proves it before its next write and before it
// returns; under a report handle it proves nothing.
func Read(tx *taskdir.ControlTransaction, digest string) (contract.ReceiptRecord, error) {
	var record contract.ReceiptRecord
	if err := tx.Read(recordname.Receipt, &record); err != nil {
		return contract.ReceiptRecord{}, admissionread.Fault(tx, err)
	}
	if err := receiptrecord.Validate(record, digest); err != nil {
		return contract.ReceiptRecord{}, tx.Refuse(task.ErrEvidenceFault)
	}
	return record, nil
}
