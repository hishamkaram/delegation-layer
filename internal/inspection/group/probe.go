package group

import (
	"context"
	"errors"
	"os"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	"github.com/hishamkaram/delegation-layer/internal/inspection/group/internal/edgerecord"

	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// ProbeGroupContext checks an established current group without creating a
// journal, observation, or permit. The caller keeps its supervisor generation
// stable while obtaining the snapshot and performing this check.
func ProbeGroupContext(ctx context.Context, store *taskdir.Store, binding supervisorref.SupervisorRef, snapshot queuestatus.QueueSnapshot) (ready bool, resultErr error) {
	if ctx == nil {
		return false, errors.New("nil inspection context")
	}
	expected, err := expectedGroupRequest(store, binding)
	if err != nil {
		return false, err
	}
	head, migrated, err := ReadGroupHead(ctx, store)
	if task.RecordAbsent(err) {
		return false, nil
	}
	if err != nil || !grouprecord.SameGroupRequest(head, expected) {
		return false, err
	}
	if migrated {
		// A migrated head is ready only behind its chain proof memo. The
		// probe writes nothing: without the memo it defers to the exclusive
		// path, which proves the chain and materializes the journal.
		witnessed, witnessErr := migratedHeadWitnessed(ctx, store, head)
		if witnessErr != nil || !witnessed {
			return false, witnessErr
		}
	}
	control, err := openMigrationControl(ctx, store, head, false)
	if task.RecordAbsent(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer func() { resultErr = errors.Join(resultErr, control.Close()) }()
	err = control.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		return verifyExistingGroupObservation(tx, head, snapshot)
	})
	// Only a plain absence means the group is not established yet. An
	// absence joined with a failed proof of the records already verified is
	// uncertain durability, which the caller must see.
	if task.RecordAbsent(err) {
		return false, nil
	}
	return err == nil, err
}

func verifyExistingGroupObservation(tx *taskdir.ControlTransaction, head grouprecord.GroupRequestRecord, snapshot queuestatus.QueueSnapshot) error {
	var request grouprecord.GroupRequestRecord
	if err := tx.Read(groupRequestRecordName, &request); err != nil {
		return err
	}
	if !grouprecord.SameGroupRequest(request, head) {
		return tx.Refuse(task.ErrEvidenceFault)
	}
	if err := tx.Verify(groupRequestRecordName, request); err != nil {
		return err
	}
	if _, found := snapshot.Groups[request.Name]; !found {
		return os.ErrNotExist
	}
	observation, err := grouprecord.GroupObservationForSnapshot(request, edgerecord.Digest(request), snapshot)
	if err != nil {
		return err
	}
	var recorded grouprecord.GroupObservationRecord
	if err := tx.Read(groupObservationRecordName, &recorded); err != nil {
		if task.RecordAbsent(err) {
			return err // A missing observation stays a plain absence.
		}
		return prooferr.Classify(task.ErrEvidenceFault, err)
	}
	return tx.Verify(groupObservationRecordName, observation)
}
