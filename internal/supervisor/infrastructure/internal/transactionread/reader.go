package transactionread

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/nativeproof"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	startupsettlement "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/settlement"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Enumeration and record reads both use the active transaction, without
// recursively entering ControlDir.WithLock. Enumeration is discovery only: the
// transaction's proof covers the records its consumers then read by name.
type Reader struct{ tx *taskdir.ControlTransaction }

// Borrow is valid only inside the caller's transaction. Its reads remain
// provisional until the caller's final proof succeeds.
func Borrow(tx *taskdir.ControlTransaction) Reader { return Reader{tx} }

func (r Reader) Names(ctx context.Context) ([]string, error) {
	if err := r.Native().ContextFault(ctx); err != nil {
		return nil, err
	}
	names, err := r.tx.RecordNames()
	return names, errors.Join(err, r.Native().ContextFault(ctx))
}

func (r Reader) Refuse(verdict error) error { return r.tx.Refuse(verdict) }

func (r Reader) ReadIntent(ctx context.Context, name string) (infrastartup.StartupIntent, error) {
	if err := r.Native().ContextFault(ctx); err != nil {
		return infrastartup.StartupIntent{}, err
	}
	var record infrastartup.StartupIntent
	if err := r.tx.Read(name, &record); err != nil {
		return infrastartup.StartupIntent{}, err
	}
	return record, r.Native().ContextFault(ctx)
}

func (r Reader) ReadAssumption(ctx context.Context, name string) (infrastartup.StartupAssumption, error) {
	if err := r.Native().ContextFault(ctx); err != nil {
		return infrastartup.StartupAssumption{}, err
	}
	var record infrastartup.StartupAssumption
	if err := r.tx.Read(name, &record); err != nil {
		return infrastartup.StartupAssumption{}, err
	}
	return record, r.Native().ContextFault(ctx)
}

func (r Reader) ReadPublication(ctx context.Context, name string) (infrastartup.OwnerPublication, error) {
	if err := r.Native().ContextFault(ctx); err != nil {
		return infrastartup.OwnerPublication{}, err
	}
	var record infrastartup.OwnerPublication
	if err := r.tx.Read(name, &record); err != nil {
		return infrastartup.OwnerPublication{}, err
	}
	return record, r.Native().ContextFault(ctx)
}

// The transaction stays private. History decisions can read only the requested
// settlement and return refusals and independent faults through this same proof.
func (r Reader) ReadSettlement(sequence uint64, out *startupsettlement.Record) error {
	return r.tx.Read(recordpath.SettlementName(sequence), out)
}

// Native observes only faults independent of this transaction’s record reads.
func (r Reader) Native() nativeproof.Observations { return nativeproof.Borrow(r.tx) }
