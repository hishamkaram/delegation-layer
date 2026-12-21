package maintenanceclaims

import (
	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/claimrecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/evidenceread"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/facterr"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/receiptrecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Validate(tx *taskdir.ControlTransaction, id, digest string) error {
	for _, name := range []string{recordname.Submission, recordname.Start} {
		record, err := evidenceread.Optional[contract.SubmissionRecord](tx, name)
		if err != nil {
			return err
		}
		if record == nil {
			continue
		}
		if err = claimrecord.Validate(*record); err != nil {
			return tx.Refuse(facterr.Evidence(id, name, "invalid_evidence_record", err))
		}
		if record.RequestSHA256 != digest {
			return tx.Refuse(facterr.Evidence(id, name, "invalid_evidence_record", taskfault.ErrIdentityMismatch))
		}
	}
	receipt, err := evidenceread.Optional[contract.ReceiptRecord](tx, recordname.Receipt)
	if err != nil {
		return err
	}
	if receipt != nil && receiptrecord.Validate(*receipt, digest) != nil {
		return tx.Refuse(facterr.Evidence(id, recordname.Receipt, "invalid_evidence_record", task.ErrEvidenceFault))
	}
	return nil
}
