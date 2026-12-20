package receiptrecord

import (
	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func Validate(record contract.ReceiptRecord, digest string) error {
	if record.SchemaVersion != task.SchemaVersion || record.RequestSHA256 != digest || record.NumericTaskID == nil || *record.NumericTaskID < 0 {
		return task.ErrEvidenceFault
	}
	return nil
}
