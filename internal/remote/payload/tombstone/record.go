package tombstone

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/remote/payload/bytejournal"
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type RetirementRecord struct {
	Version       int                         `json:"version"`
	RootID        string                      `json:"root_id"`
	TaskID        string                      `json:"task_id"`
	Role          remotedata.Role             `json:"role"`
	StorageLayout taskremote.RemoteDataLayout `json:"storage_layout,omitempty"`
	Families      []remotedata.Family         `json:"families"`
	CreatedAt     string                      `json:"created_at"`
}

// CheckTransaction refuses a use of retired data. The refusal rests
// on the tombstone, whose publisher may have stopped before its barrier, so
// the tombstone is proven durable before the refusal is given.
func CheckTransaction(tx *taskdir.ControlTransaction) error {
	var record RetirementRecord
	if err := tx.Read("retirement.json", &record); err != nil {
		if task.RecordAbsent(err) {
			return nil
		}
		return err
	}
	return tx.Refuse(taskdir.ErrRemoteDataRetired)
}

func validateRetirement(record RetirementRecord, rootID, id string, role remotedata.Role) error {
	if record.Version != 1 || record.RootID != rootID || record.TaskID != id || record.Role != role {
		return taskfault.ErrIdentityMismatch
	}
	if err := record.StorageLayout.Validate(); err != nil {
		return err
	}
	if _, err := time.Parse(time.RFC3339Nano, record.CreatedAt); err != nil {
		return task.ErrEvidenceFault
	}
	expected := remotedata.Families(role)
	if len(record.Families) != len(expected) {
		return task.ErrEvidenceFault
	}
	for i, f := range expected {
		if record.Families[i] != f {
			return task.ErrEvidenceFault
		}
	}
	return nil
}

func ReadRetirement(ctx context.Context, reader *taskdir.ReadOnlyStore, id string, role remotedata.Role) (record RetirementRecord, present bool, err error) {
	if role != remotedata.Origin && role != remotedata.Destination {
		return record, false, task.ErrEvidenceFault
	}
	err = reader.ReadRemoteRecord(ctx, id, role == remotedata.Origin, false, "retirement.json", &record)
	if task.RecordAbsent(err) {
		return record, false, nil
	}
	if err != nil {
		return record, false, err
	}
	err = validateRetirement(record, reader.RootID(), id, role)
	if err != nil {
		return record, false, err
	}
	layout, err := bytejournal.CurrentLayout(ctx, reader, id, role)
	if err == nil && layout != record.StorageLayout {
		err = taskfault.ErrIdentityMismatch
	}
	return record, err == nil, err
}

func OriginRetired(ctx context.Context, store *taskdir.Store, id string) (retired bool, resultErr error) {
	reader, err := store.RemoteReader(ctx, store.Root)
	if err != nil {
		return false, err
	}
	defer func() { resultErr = errors.Join(resultErr, reader.Close()) }()
	_, retired, err = ReadRetirement(ctx, reader, id, remotedata.Origin)
	return retired, err
}

func OpenJournal(ctx context.Context, store *taskdir.Store, id string, role remotedata.Role, create bool) (*taskdir.ControlDir, error) {
	if role == remotedata.Origin {
		return store.OpenRemoteReferenceContext(ctx, id, create)
	}
	return store.OpenRemoteInputJournalContext(ctx, id, create)
}

// ProveTombstone reads a task's retirement tombstone for a caller that acts
// on it. The tombstone's publisher may have stopped before its barrier, so
// the record, and every verdict decided from it, is returned only once its
// read is proven. An absent journal or tombstone is returned as that
// absence, which issues no barrier.
func ProveTombstone(ctx context.Context, store *taskdir.Store, id string, role remotedata.Role, layout taskremote.RemoteDataLayout) (record RetirementRecord, resultErr error) {
	if role != remotedata.Origin && role != remotedata.Destination {
		return record, task.ErrEvidenceFault
	}
	journal, err := OpenJournal(ctx, store, id, role, false)
	if err != nil {
		return record, err
	}
	defer func() { resultErr = errors.Join(resultErr, journal.Close()) }()
	return ReadProven(ctx, journal, store.RootID, id, role, layout)
}

func ReadProven(ctx context.Context, journal *taskdir.ControlDir, rootID, id string, role remotedata.Role, layout taskremote.RemoteDataLayout) (RetirementRecord, error) {
	transaction := func(fn func(*taskdir.ControlTransaction) error) error { return journal.WithLock(ctx, fn) }
	return taskdir.ControlValue(transaction, func(tx *taskdir.ControlTransaction) (RetirementRecord, error) {
		var existing RetirementRecord
		if readErr := tx.Read("retirement.json", &existing); readErr != nil {
			return RetirementRecord{}, readErr
		}
		// Every verdict below is decided from this read, so each is
		// returned only once the read is proven.
		if validateErr := validateRetirement(existing, rootID, id, role); validateErr != nil {
			return RetirementRecord{}, tx.Refuse(validateErr)
		}
		if existing.StorageLayout != layout {
			return RetirementRecord{}, tx.Refuse(taskfault.ErrIdentityMismatch)
		}
		return existing, nil
	})
}
