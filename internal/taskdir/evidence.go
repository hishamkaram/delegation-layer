package taskdir

import (
	"context"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimepath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
)

// LoadDurableLifetimeEvidenceContext reads every lifetime record once and
// proves the ones it read durable. A publication that failed after its link
// leaves a record visible but not durable, so a caller that acts on lifetime
// records takes this proof instead of a plain read. accept sees the records
// first: evidence it refuses, such as a closure still pending, costs no
// barrier and returns its error. The closure the records form stays the
// caller's pure decision through lifetimeclosure.ResolveLifetimeClosure. No record
// means nothing to prove: absence stays guarded by the lifetime-owner lease.
func (td *TaskDir) LoadDurableLifetimeEvidenceContext(ctx context.Context, accept lifetimeread.LifetimeEvidenceAccept) (Durable[lifetimeclosure.LifetimeEvidence], error) {
	evidence, err := lifetimeread.LoadRecords(ctx, td)
	if err != nil {
		return Durable[lifetimeclosure.LifetimeEvidence]{}, err
	}
	if err = accept(evidence); err != nil {
		return Durable[lifetimeclosure.LifetimeEvidence]{}, err
	}
	if lifetimeread.Empty(evidence) {
		return durable(evidence), nil
	}
	if err = td.store.acknowledgeDirectory(filepath.Join(td.Dir, lifetimepath.Directory)); err != nil {
		return Durable[lifetimeclosure.LifetimeEvidence]{}, err
	}
	return durable(evidence), nil
}

// TransactionReader reuses canonical lifetime readers under an already held
// transaction. It grants no transition or write methods and never reacquires
// the operation lock. An escaped reader refuses after its callback ends.
func (l *ControlLifetime) TransactionReader(tx *ControlTransaction) (lifetimeread.ControlLifetimeRecords, error) {
	if err := l.validateLifetimeOperation(false); err != nil {
		return nil, err
	}
	if tx == nil || tx.d != l.control {
		return nil, task.ErrInvalidPermit
	}
	if err := tx.enter(); err != nil {
		return nil, err
	}
	tx.leave()
	return controlLifetimeTransactionReader{tx: tx, lifetime: l}, nil
}

func (r controlLifetimeTransactionReader) ReadLifetimeUnlaunchedContext(context.Context) (*lifetimerecord.LifetimeUnlaunchedRecord, error) {
	return readControlLifetimeUnlaunchedTx(r.tx, r.lifetime)
}

var _ lifetimeread.ControlLifetimeRecords = controlLifetimeTransactionReader{}

// A transaction reader reuses the same dependency loader without reacquiring
// the control lock. It supplies storage reads only, never closure decisions.
type controlLifetimeTransactionReader struct {
	tx       *ControlTransaction
	lifetime *ControlLifetime
}

func (r controlLifetimeTransactionReader) ReadLifetimeIntentContext(context.Context) (*lifetimerecord.LifetimeIntentRecord, error) {
	return readControlLifetimeIntentTx(r.tx, r.lifetime)
}

func (r controlLifetimeTransactionReader) ReadLifetimeRegistrationContext(context.Context) (*lifetimerecord.LifetimeRegistrationRecord, error) {
	record, _, err := readControlLifetimeRegistrationTx(r.tx, r.lifetime)
	return record, err
}

func (r controlLifetimeTransactionReader) ReadLifetimeWorkerContext(context.Context) (*lifetimerecord.LifetimeWorkerRecord, error) {
	return readControlLifetimeWorkerTx(r.tx, r.lifetime)
}

func (r controlLifetimeTransactionReader) ReadLifetimeWorkerWaitContext(context.Context) (*lifetimerecord.LifetimeWorkerWaitRecord, error) {
	return readControlLifetimeWorkerWaitTx(r.tx, r.lifetime)
}

func (r controlLifetimeTransactionReader) ReadLifetimeLaunchesContext(context.Context) ([]lifetimerecord.LifetimeLaunchRecord, error) {
	_, digest, err := readControlLifetimeRegistrationTx(r.tx, r.lifetime)
	if err != nil && !task.RecordAbsent(err) {
		return nil, err
	}
	// An orphan launch must be seen and rejected even without a registration.
	return readControlLifetimeLaunchesTx(r.tx, r.lifetime, digest)
}

func (r controlLifetimeTransactionReader) ReadLifetimeTerminationContext(context.Context) (*lifetimerecord.LifetimeTerminationRecord, error) {
	return readBoundControlLifetimeTerminationTx(r.tx, r.lifetime)
}

var _ lifetimeread.Reader = controlLifetimeTransactionReader{}
