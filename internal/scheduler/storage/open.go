// Package storage opens the recurring-schedule scheduler's storage for
// one state root. It is unrelated to the pueue supervisor that runs admitted
// tasks. Ordinary task commands do not open this optional storage.
package storage

import (
	"context"
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/internal/sqlitestore"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Open opens the current scheduler store of a state root. It never creates or
// migrates the database and does not take the owner lease, so it works while
// another process holds that lease. A missing or uninitialized database
// returns an fs.ErrNotExist error.
func Open(ctx context.Context, store *taskdir.Store) (contract.Store, error) {
	if store == nil {
		return nil, errors.New("scheduler open requires a state store")
	}
	opened, err := sqlitestore.Open(ctx, store.Root, store.RootID)
	if err != nil {
		return nil, err
	}
	return opened, nil
}

// OpenReadOnly opens existing scheduler metadata for passive commands without
// acquiring execution capabilities or running task-store filesystem probes.
// SQLite retains its normal bounded transaction and contention semantics.
func OpenReadOnly(ctx context.Context, store *taskdir.ReadOnlyStore) (contract.Store, error) {
	if store == nil {
		return nil, errors.New("scheduler read requires a state reader")
	}
	opened, err := sqlitestore.OpenReadOnly(ctx, store.Root(), store.RootID())
	if err != nil {
		return nil, err
	}
	return opened, nil
}

// Compatibility and its classification belong to the scheduler storage owner.
type Compatibility = sqlitestore.Compatibility

const (
	CompatibilityAbsent                = sqlitestore.CompatibilityAbsent
	CompatibilityCompatible            = sqlitestore.CompatibilityCompatible
	CompatibilityMigrationRequired     = sqlitestore.CompatibilityMigrationRequired
	CompatibilityNewerSchema           = sqlitestore.CompatibilityNewerSchema
	CompatibilityIncompatible          = sqlitestore.CompatibilityIncompatible
	CompatibilityObservationIncomplete = sqlitestore.CompatibilityObservationIncomplete
)

// CompatibilityOf preserves storage classification through wrapped/joined errors.
func CompatibilityOf(err error) Compatibility { return sqlitestore.CompatibilityOf(err) }

// Explain returns the storage owner's public text for what it found wrong with
// the schedule database, or nothing when no single finding is the whole error.
func Explain(err error) string { return sqlitestore.Explain(err) }

// ObserveCompatibility reads existing metadata only. It neither creates task
// state nor acquires scheduler ownership, and closes every read handle it opens.
func ObserveCompatibility(ctx context.Context, root string, registry predicate.Registry) Compatibility {
	if _, err := os.Lstat(sqlitestore.DatabasePath(root)); err != nil {
		return CompatibilityOf(err)
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, registry)
	if err != nil {
		return CompatibilityObservationIncomplete
	}
	store, openErr := OpenReadOnly(ctx, reader)
	if store != nil {
		openErr = errors.Join(openErr, store.Close())
	}
	return CompatibilityOf(errors.Join(openErr, reader.Close()))
}
