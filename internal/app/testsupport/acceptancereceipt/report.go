package acceptancereceipt

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Read reads the origin's acceptance receipt as a report.
// Production never reads it back; it is published create-once so that a
// conflicting later acceptance is refused.
func Read(t *testing.T, origin *taskdir.Store, id string) (accepted remote.Acceptance, resultErr error) {
	t.Helper()
	journal, err := origin.OpenRemoteReferenceContext(t.Context(), id, false)
	if err != nil {
		return accepted, err
	}
	defer func() { resultErr = errors.Join(resultErr, journal.Close()) }()
	err = journal.ReadWithLock(t.Context(), taskdir.ObserveControlReads, func(tx *taskdir.ControlTransaction) error {
		return tx.Read("accepted.json", &accepted)
	})
	return accepted, err
}
