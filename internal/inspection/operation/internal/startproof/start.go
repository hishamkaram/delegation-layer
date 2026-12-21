package startproof

import (
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/claimrecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Require(tx *taskdir.ControlTransaction, digest string, deadline, completed time.Time) error {
	var start contract.StartRecord
	if err := tx.Read(recordname.Start, &start); err != nil {
		return err
	}
	if err := claimrecord.Validate(start); err != nil || start.RequestSHA256 != digest {
		return tx.Refuse(task.ErrEvidenceFault)
	}
	started, err := contract.CanonicalTimestamp("inspection start", start.CreatedAt)
	if err != nil || completed.Before(started) || !started.Before(deadline) {
		return tx.Refuse(task.ErrEvidenceFault)
	}
	return nil
}
