package taskdir

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/macsession"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

const providerSessionRecordName = "provider.session.json"

// ProviderSessionRecord is the macOS security session in which the runner
// launched the provider. The runner shares that session with its provider
// child, so this is the exact context of the provider's credential access.
//
// It is advisory context, never execution, predicate or publication evidence:
// the outcome, registration and replay contracts do not read it. The runner
// holding the task's start permit is its only writer, once; a task without it
// (older release, unsupported platform, failed write) has no session fact.
type ProviderSessionRecord struct {
	SchemaVersion int                    `json:"schema_version"`
	RootID        string                 `json:"root_id"`
	TaskID        string                 `json:"task_id"`
	SpecSHA256    string                 `json:"spec_sha256"`
	MetaSHA256    string                 `json:"meta_sha256"`
	Session       macsession.Observation `json:"session"`
}

func (r ProviderSessionRecord) validate(rootID, taskID string) error {
	if r.SchemaVersion != task.SchemaVersion || r.RootID != rootID || r.TaskID != taskID || r.SpecSHA256 == "" || r.MetaSHA256 == "" || !r.Session.Valid() {
		return fmt.Errorf("%w: invalid provider session record", task.ErrInvariantFault)
	}
	return nil
}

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
	record := ProviderSessionRecord{SchemaVersion: task.SchemaVersion, RootID: start.RootID, TaskID: start.TaskID, SpecSHA256: start.SpecSHA256, MetaSHA256: start.MetaSHA256, Session: session}
	if err = record.validate(td.store.RootID, td.TaskID); err != nil {
		return err
	}
	return td.commitRecord(providerSessionRecordName, record)
}

// ReadProviderSessionContext returns the recorded provider session. found is
// false when the task has no record. A present record that is unreadable or
// does not describe this task is an error, never a session fact.
func (td *TaskDir) ReadProviderSessionContext(ctx context.Context) (record ProviderSessionRecord, found bool, err error) {
	if ctx == nil {
		return ProviderSessionRecord{}, false, context.Canceled
	}
	if err = ctx.Err(); err != nil {
		return ProviderSessionRecord{}, false, err
	}
	path := filepath.Join(td.Dir, providerSessionRecordName)
	present, err := td.store.entryExists(path)
	if err != nil || !present {
		return ProviderSessionRecord{}, false, err
	}
	if err = td.store.readRecordContext(ctx, path, &record); err != nil {
		return ProviderSessionRecord{}, false, err
	}
	if err = record.validate(td.store.RootID, td.TaskID); err != nil {
		return ProviderSessionRecord{}, false, err
	}
	return record, true, nil
}
