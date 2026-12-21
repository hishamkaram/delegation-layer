package task

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/pathstate"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

// RecordAbsent reports only a direct, non-contextual record absence.
// Store readers must add ErrIdentityMismatch or ErrEvidenceFault after a
// primary record has been read and a required dependency is missing.
// Every leaf cause must be an absence: a join that also carries an I/O,
// permission, or lock-release failure is a fault, not an absent record. A
// failed proof is never absence, whatever cause its barrier reported.
func RecordAbsent(err error) bool {
	if errors.Is(err, prooferr.ErrUncertainDurability) ||
		errors.Is(err, recordfault.ErrIdentityMismatch) ||
		errors.Is(err, ErrEvidenceFault) ||
		errors.Is(err, context.Canceled) ||
		errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	return pathstate.OnlyMissing(err)
}
