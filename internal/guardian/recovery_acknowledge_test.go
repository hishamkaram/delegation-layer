package guardian

import (
	"context"
	"errors"
	"fmt"
	"testing"

	guardianrecordfixture "github.com/hishamkaram/delegation-layer/internal/guardian/internal/recordfixture"
	guardiantimeline "github.com/hishamkaram/delegation-layer/internal/guardian/internal/testsupport/timeline"
	guardianrecovery "github.com/hishamkaram/delegation-layer/internal/guardian/recovery"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

type acknowledgeOnlyRecoveryRecords struct {
	*guardianrecordfixture.Journal
	t *testing.T
}

func (r acknowledgeOnlyRecoveryRecords) RecordLifetimeWorkerAbsenceContext(context.Context, lifetimerecord.LifetimeAbsenceProof, string) (*lifetimerecord.LifetimeWorkerWaitRecord, error) {
	r.t.Fatal("recovery recorded an absence over unacknowledged evidence")
	return nil, nil
}

// Owned recovery of every record family proves the records it read durable
// before it acts on them: a failed barrier stops recovery, rather than
// letting it record an absence over evidence a crash could still remove.
func TestReconcileRecordsOwnedProvesEvidenceBeforeActing(t *testing.T) {
	barrierErr := fmt.Errorf("%w: injected directory barrier failure", prooferr.ErrUncertainDurability)
	records := guardianrecordfixture.New(guardianrecordfixture.Script{
		Timeline: &guardiantimeline.Timeline{}, AcknowledgeErr: barrierErr,
		ExistingIntent: &lifetimerecord.LifetimeIntentRecord{BootID: "unproven-boot"},
	})
	err := guardianrecovery.ReconcileRecordsOwned(t.Context(), acknowledgeOnlyRecoveryRecords{Journal: records, t: t})
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("recovery over unproven evidence = %v, want uncertain durability before any decision", err)
	}
	if records.Acknowledgements() != 1 {
		t.Fatalf("acknowledgements = %d, want 1", records.Acknowledgements())
	}
}
