package taskdir

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/launchinventory"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/persisttime"
)

// readLifetimeLaunchInventory streams one rooted directory a name at a time
// and returns the sorted launch sequences it holds. The shared count is
// enforced while enumerating, before any record is read; non-launch entries
// are skipped without being retained. refusal is the verdict on a listed
// name, kept apart from err, the directory and context faults, so a
// transaction can release it only once the listing is proven.
func (s *Store) readLifetimeLaunchInventory(ctx context.Context, path string, naming launchinventory.Naming) (sequences []uint64, refusal, err error) {
	if err = persisttime.Err(ctx); err != nil {
		return nil, nil, err
	}
	dir, err := s.openDir(path)
	if err != nil {
		return nil, nil, err
	}
	return launchinventory.Scan(ctx, dir, naming)
}

// lifetimeLaunchSequences inventories this operation's launch records under
// the enclosing WithLock leases. A refusal rests on a listed name, so that
// listing is marked for the proof the caller's Refuse issues.
func (tx *ControlTransaction) lifetimeLaunchSequences() (sequences []uint64, refusal, err error) {
	if err = tx.enter(); err != nil {
		return nil, nil, err
	}
	defer tx.leave()
	sequences, refusal, err = tx.d.store.readLifetimeLaunchInventory(tx.ctx, tx.d.dir, launchinventory.Control())
	if refusal != nil || err == nil && len(sequences) > 0 {
		tx.noteListed()
	}
	return sequences, refusal, tx.IndependentNative(err)
}

// refuseInventoriedLifetimeLaunchReadTx keeps a listed record that cannot be
// read from ever reading as absent. A listed record now missing, or one whose
// content failed, is a verdict on what was listed and read, released through
// the transaction only once proven.
func refuseInventoriedLifetimeLaunchReadTx(tx *ControlTransaction, name string, err error) error {
	if task.RecordAbsent(err) {
		return tx.Refuse(launchinventory.Missing(name, err))
	}
	return refuseControlLifetimeReadTx(tx, name, err)
}
