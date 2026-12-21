package infrastructure

import (
	"context"
	"os"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/nativeproof"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	startupsettlement "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/settlement"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupread"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/transactionread"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// settleStartup derives every observation within one checked lease transaction.
// An existing equal observation returns created=false and grants no fresh work.
// The record and created flag are returned only once the transaction, including
// its final proof, succeeds; a failed publication returns neither.
func (j *intentJournal) settleStartup(ctx context.Context, lease *Lease, reference infrastartup.StartupReference) (startupsettlement.Record, bool, error) {
	settled, err := leaseValue(ctx, j, lease, func(tx *taskdir.ControlTransaction) (settledStartup, error) {
		return j.settleStartupRecord(ctx, tx, reference)
	})
	return settled.record, settled.created, err
}

// settleStartupRecord reads or creates the settlement inside settleStartup's
// lease transaction; its result is data until that transaction succeeds.
func (j *intentJournal) settleStartupRecord(ctx context.Context, tx *taskdir.ControlTransaction, reference infrastartup.StartupReference) (settledStartup, error) {
	reader := transactionread.Borrow(tx)
	evidence, bootID, listed, err := j.currentSettlementEvidence(ctx, tx, reader, reference)
	if err != nil {
		return settledStartup{}, err
	}
	var record startupsettlement.Record
	if err = tx.Read(recordpath.SettlementName(reference.Sequence), &record); err == nil {
		if err = evidence.Reobserve(record, bootID, nativeproof.Borrow(tx).ProcessPresent); err != nil {
			return settledStartup{}, err
		}
		if err = tx.Verify(recordpath.SettlementName(reference.Sequence), record); err != nil {
			return settledStartup{}, err
		}
		return settledStartup{record: record}, nil
	}
	if !task.RecordAbsent(err) {
		return settledStartup{}, err
	}
	if listed {
		return settledStartup{}, prooferr.Classify(task.ErrEvidenceFault, err)
	}
	record, err = evidence.Observe(reference, bootID, time.Now().UTC(), nativeproof.Borrow(tx).ProcessPresent)
	if err != nil {
		return settledStartup{}, err
	}
	if err = ctx.Err(); err != nil {
		return settledStartup{}, tx.IndependentNative(err)
	}
	// A native pin fault rests on none of the records read; a root identity
	// verdict does, so only the former survives a failed final proof.
	if err = j.checkRoot(ctx); err != nil {
		return settledStartup{}, tx.IndependentNative(err)
	}
	created, err := tx.Put(recordpath.SettlementName(reference.Sequence), record)
	if err != nil {
		return settledStartup{}, err
	}
	return settledStartup{record: record, created: created}, nil
}

// settledStartup is a settlement and whether this transaction created it.
type settledStartup struct {
	record  startupsettlement.Record
	created bool
}

func (j *intentJournal) currentSettlementEvidence(ctx context.Context, tx *taskdir.ControlTransaction, reader startupread.OwnerReader, reference infrastartup.StartupReference) (startupsettlement.Evidence, string, bool, error) {
	if err := reference.Validate(); err != nil {
		return startupsettlement.Evidence{}, "", false, err
	}
	latest, found, err := startupread.LatestPinnedIntent(ctx, reader, j.pin)
	if err != nil {
		return startupsettlement.Evidence{}, "", false, err
	}
	if !found {
		return startupsettlement.Evidence{}, "", false, os.ErrNotExist
	}
	if err = reference.ValidateIntent(latest); err != nil {
		return startupsettlement.Evidence{}, "", false, err
	}
	listed, err := startupsettlement.ValidateInventory(ctx, reader, j.pin, reference)
	if err != nil {
		return startupsettlement.Evidence{}, "", false, err
	}
	evidence, err := startupsettlement.Load(ctx, reader, j.pin, reference)
	if err != nil {
		return startupsettlement.Evidence{}, "", false, err
	}
	bootID, err := nativeproof.Borrow(tx).CurrentBoot()
	if err != nil {
		return startupsettlement.Evidence{}, "", false, err
	}
	if bootid.Compare(j.bootID, bootID) != bootid.Same {
		return startupsettlement.Evidence{}, "", false, infraorigin.ErrIdentity
	}
	if err = startupsettlement.ValidateBoot(evidence.Intent, j.pin, bootID); err != nil {
		return startupsettlement.Evidence{}, "", false, err
	}
	return evidence, bootID, listed, nil
}

// readSettlementEvidence loads one attempt's evidence and its settlement in a
// single proven read. A nil settlement means the attempt is not yet settled.
func (j *intentJournal) readSettlementEvidence(ctx context.Context, reference infrastartup.StartupReference) (startupsettlement.Evidence, *startupsettlement.Record, error) {
	read, err := historicalValue(ctx, j, func(tx *taskdir.ControlTransaction, reader startupread.OwnerReader, pin taskdir.RootPin) (settlementRead, error) {
		evidence, err := startupsettlement.Load(ctx, reader, pin, reference)
		if err != nil {
			return settlementRead{}, err
		}
		var saved startupsettlement.Record
		if err = tx.Read(recordpath.SettlementName(reference.Sequence), &saved); task.RecordAbsent(err) {
			return settlementRead{evidence: evidence}, nil
		} else if err != nil {
			return settlementRead{}, err
		}
		if err = evidence.Validate(saved); err != nil {
			return settlementRead{}, err
		}
		return settlementRead{evidence: evidence, record: &saved}, nil
	})
	return read.evidence, read.record, err
}

// settlementRead is one attempt's evidence and its settlement, nil when the
// attempt is not yet settled.
type settlementRead struct {
	evidence startupsettlement.Evidence
	record   *startupsettlement.Record
}
