package taskdir

import (
	"context"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/macsession"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/providersession"
)

// RecordProviderSession commits the provider session for the exact start the
// permit authorizes. Callers treat a failure as a missing advisory fact; it
// must not prevent the provider launch.
func (td *TaskDir) RecordProviderSession(permit *StartPermit, session macsession.Observation) error {
	start, err := permit.Record()
	if err != nil {
		return err
	}
	if start.RootID != td.store.RootID || start.TaskID != td.TaskID {
		return task.ErrInvalidPermit
	}
	record := providersession.ProviderSessionRecord{SchemaVersion: task.SchemaVersion, RootID: start.RootID, TaskID: start.TaskID, SpecSHA256: start.SpecSHA256, MetaSHA256: start.MetaSHA256, Session: session}
	if err = record.Validate(td.store.RootID, td.TaskID); err != nil {
		return err
	}
	return td.commitRecord(providersession.Name, record)
}

// ReadProviderSessionContext returns the recorded provider session. found is
// false when the task has no record. A present record that is unreadable or
// does not describe this task is an error, never a session fact.
func (td *TaskDir) ReadProviderSessionContext(ctx context.Context) (record providersession.ProviderSessionRecord, found bool, err error) {
	if ctx == nil {
		return providersession.ProviderSessionRecord{}, false, context.Canceled
	}
	if err = ctx.Err(); err != nil {
		return providersession.ProviderSessionRecord{}, false, err
	}
	path := filepath.Join(td.Dir, providersession.Name)
	present, err := td.store.entryExists(path)
	if err != nil || !present {
		return providersession.ProviderSessionRecord{}, false, err
	}
	if err = td.store.readRecordContext(ctx, path, &record); err != nil {
		return providersession.ProviderSessionRecord{}, false, err
	}
	if err = record.Validate(td.store.RootID, td.TaskID); err != nil {
		return providersession.ProviderSessionRecord{}, false, err
	}
	return record, true, nil
}
