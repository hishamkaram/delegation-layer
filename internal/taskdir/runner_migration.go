package taskdir

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/runnermigration"
)

// RecordManagedRunnerMigration preserves verified managed ownership for a
// legacy task whose immutable metadata predates RunnerOwnership.
func (td *TaskDir) RecordManagedRunnerMigrationContext(ctx context.Context) (resultErr error) {
	if td == nil || td.store == nil {
		return task.ErrInvalidPermit
	}
	if ctx == nil {
		return context.Canceled
	}
	if err := td.store.maintLock.LockSH(ctx); err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, td.store.maintLock.Unlock()) }()
	_, meta, specSHA256, metaSHA256, err := td.loadAndValidatePreparedSetContext(ctx)
	if err != nil {
		return err
	}
	if err = runnermigration.Eligible(meta); err != nil {
		return err
	}
	// The receipt is derived from the prepared records just read, so they
	// are proven durable before it can be published.
	if err = td.store.acknowledgeDirectory(td.Dir); err != nil {
		return err
	}
	record := runnermigration.Candidate(td.store.RootID, td.TaskID, meta, specSHA256, metaSHA256)
	return td.recordSameContext(ctx, runnermigration.Name, record, func() (bool, error) {
		_, readErr := td.readManagedRunnerMigrationContext(ctx)
		return readErr == nil, readErr
	})
}

// HasManagedRunnerMigration validates the migration receipt against the
// immutable task records before exposing its ownership decision.
func (td *TaskDir) HasManagedRunnerMigration() (bool, error) {
	return td.HasManagedRunnerMigrationContext(context.Background())
}

func (td *TaskDir) HasManagedRunnerMigrationContext(ctx context.Context) (bool, error) {
	_, err := td.readManagedRunnerMigrationContext(ctx)
	if task.RecordAbsent(err) {
		return false, nil
	}
	return err == nil, err
}

func (td *TaskDir) readManagedRunnerMigrationContext(ctx context.Context) (*runnermigration.Record, error) {
	if td == nil || td.store == nil {
		return nil, task.ErrInvalidPermit
	}
	_, meta, specSHA256, metaSHA256, err := td.loadAndValidatePreparedSetContext(ctx)
	if err != nil {
		return nil, err
	}
	var record runnermigration.Record
	if err = td.store.readRecordContext(ctx, filepath.Join(td.Dir, runnermigration.Name), &record); err != nil {
		return nil, err
	}
	if err = runnermigration.Validate(record); err != nil {
		return nil, err
	}
	if err = runnermigration.Match(record, td.store.RootID, td.TaskID, meta, specSHA256, metaSHA256); err != nil {
		return nil, err
	}
	return &record, nil
}
