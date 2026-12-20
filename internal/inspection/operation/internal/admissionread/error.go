package admissionread

import (
	"errors"
	"syscall"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Fault classifies only a finding about the record, while the transaction can
// still prove it. Failure to obtain the bytes or to acquire or release
// the journal lease says nothing about record validity.
func Fault(tx *taskdir.ControlTransaction, err error) error {
	var verdict prooferr.DurabilityVerdict
	if errors.As(err, &verdict) || errors.Is(err, syscall.ELOOP) {
		return tx.Refuse(prooferr.Classify(task.ErrEvidenceFault, err))
	}
	return err
}
