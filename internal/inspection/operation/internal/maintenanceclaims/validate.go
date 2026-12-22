package maintenanceclaims

import (
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/claimrecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/evidenceread"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/facterr"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/receiptrecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func validateBinding(record contract.SubmissionRecord, digest string) error {
	if err := claimrecord.Validate(record); err != nil {
		return err
	}
	if record.RequestSHA256 != digest {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

// ValidateSubmission checks the managed claim before an observation. Keep
// the journal's evidence verdict and maintenance's precise identity cause.
func ValidateSubmission(id, digest string, record contract.SubmissionRecord, createdFloor, deadline time.Time) error {
	err := validateBinding(record, digest)
	if err == nil {
		err = claimrecord.ValidateWindow(record.CreatedAt, createdFloor, deadline)
	} else if prooferr.DecisionIs(err, taskfault.ErrIdentityMismatch) {
		err = prooferr.Classify(task.ErrEvidenceFault, err)
	}
	if err != nil {
		return facterr.Evidence(id, recordname.Submission, "invalid_evidence_record", err)
	}
	return nil
}

func Validate(tx *taskdir.ControlTransaction, id, digest string) error {
	for _, name := range []string{recordname.Submission, recordname.Start} {
		record, err := evidenceread.Optional[contract.SubmissionRecord](tx, name)
		if err != nil {
			return err
		}
		if record == nil {
			continue
		}
		if err = validateBinding(*record, digest); err != nil {
			return tx.Refuse(facterr.Evidence(id, name, "invalid_evidence_record", err))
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
