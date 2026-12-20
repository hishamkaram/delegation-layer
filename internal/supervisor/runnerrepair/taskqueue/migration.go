package taskqueue

import (
	"context"
	"errors"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/runneridentity"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func RecordQueued(ctx context.Context, store *taskdir.Store, replacements []queueprotocol.RunnerCommandReplacement) error {
	if store == nil {
		return task.ErrInvalidPermit
	}
	if ctx == nil {
		return context.Canceled
	}
	for _, replacement := range replacements {
		if replacement.Inspection {
			continue
		}
		td, err := store.OpenTask(replacement.TaskID)
		if err != nil {
			return err
		}
		_, meta, readErr := td.PreparedRecords()
		if readErr == nil && meta == nil {
			readErr = task.ErrEvidenceFault
		}
		// The queued row is rewritten on the task records read to plan it, so
		// they are proven first: recording or replaying the migration
		// receipt barriers the task directory, and an explicit ownership has
		// the directory proven directly.
		switch {
		case readErr != nil:
		case meta.RunnerOwnership != "":
			_, readErr = td.InspectDurableContext(ctx)
		case meta.RunnerExecutable != replacement.OldRunner:
			readErr = taskfault.ErrIdentityMismatch
		default:
			readErr = RecordManagedRunnerMigration(ctx, store.Root, td, meta)
		}
		readErr = errors.Join(readErr, td.Close())
		if readErr != nil {
			return readErr
		}
	}
	return nil
}

func RecordManagedRunnerMigration(ctx context.Context, root string, td *taskdir.TaskDir, meta *taskmeta.MetaRecord) error {
	if td == nil {
		return task.ErrInvalidPermit
	}
	if ctx == nil {
		return context.Canceled
	}
	if meta == nil || meta.RunnerOwnership != "" || meta.RunnerExecutable == "" {
		return nil
	}
	migrated, err := td.HasManagedRunnerMigrationContext(ctx)
	if err != nil {
		return err
	}
	if migrated {
		// An existing receipt may still be unproven: replaying it through
		// the create-once writer acknowledges the identical winner.
		return td.RecordManagedRunnerMigrationContext(ctx)
	}
	if !runneridentity.ManagedRunnerExecutable(root, meta.RunnerExecutable, "") {
		return taskfault.ErrIdentityMismatch
	}
	return td.RecordManagedRunnerMigrationContext(ctx)
}
