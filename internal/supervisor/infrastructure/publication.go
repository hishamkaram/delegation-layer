package infrastructure

import (
	"context"
	"os"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/nativeproof"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/selfassumption"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/transactionread"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// The journal owns create-once assumption/publication records. The fixed entry
// is the intended writer; the runtime coordinator and observers read evidence.
// A false created result, including an equal winner, grants no new authority.
func (j *intentJournal) putAssumption(ctx context.Context, lease *Lease, assumption infrastartup.StartupAssumption) (bool, error) {
	return j.putAssumptionWithClock(ctx, lease, assumption, time.Now)
}

// clock is invoked inside the serialized transaction, never before lock wait.
func (j *intentJournal) putAssumptionWithClock(ctx context.Context, lease *Lease, assumption infrastartup.StartupAssumption, clock func() time.Time) (bool, error) {
	if clock == nil {
		return false, os.ErrInvalid
	}
	return leaseValue(ctx, j, lease, func(tx *taskdir.ControlTransaction) (bool, error) {
		intent, err := transactionread.Borrow(tx).CurrentUnsettled(j.pin, j.bootID, assumption.Startup)
		if err != nil {
			return false, err
		}
		if _, err = assumption.Digest(intent); err != nil {
			return false, err
		}
		if err = selfassumption.Validate(assumption, nativeproof.Borrow(tx).ProcessPresent); err != nil {
			return false, err
		}
		if err = selfassumption.RequireTimely(intent, clock()); err != nil {
			return false, err
		}
		return tx.Put(recordpath.AssumptionName(intent.Sequence), assumption)
	})
}

func (j *intentJournal) putPublication(ctx context.Context, lease *Lease, publication infrastartup.OwnerPublication) (bool, error) {
	return leaseValue(ctx, j, lease, func(tx *taskdir.ControlTransaction) (bool, error) {
		intent, err := transactionread.Borrow(tx).CurrentUnsettled(j.pin, j.bootID, publication.Startup)
		if err != nil {
			return false, err
		}
		var assumption infrastartup.StartupAssumption
		if err = tx.Read(recordpath.AssumptionName(intent.Sequence), &assumption); err != nil {
			return false, err
		}
		if _, err = publication.Digest(intent, assumption); err != nil {
			return false, err
		}
		return tx.Put(recordpath.PublicationName(intent.Sequence), publication)
	})
}
