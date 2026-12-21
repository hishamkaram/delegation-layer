package attemptlog

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	wrecord "github.com/hishamkaram/delegation-layer/internal/workspace/internal/record"
	cpremoval "github.com/hishamkaram/delegation-layer/internal/workspace/operation/internal/checkpoint"
)

// Registration reports a selection inside the borrowed transaction. The owner
// may publish it only after the transaction's durability proof succeeds.
type Registration struct {
	Attempt     checkpointcontract.CheckpointRemovalReference
	Created     bool
	HeadChanged bool
}

// Register checks the complete inventory before selecting a replay or appending.
// The caller binds the removal to this checkpoint and owns the lock.
func Register(tx *taskdir.ControlTransaction, checkpointID string, request contract.OperationRequest, digest string, expectedHead uint64) (Registration, error) {
	attempts, err := Read(tx, checkpointID)
	if err != nil {
		return Registration{}, err
	}
	existing, replay, headChanged := cpremoval.SelectAttempt(attempts, request.OperationID, expectedHead)
	if replay {
		err = checkpointcontract.ValidateCheckpointRemovalReference(existing, request, digest)
		return Registration{Attempt: existing}, wrecord.Refuse(tx, err)
	}
	if headChanged {
		return Registration{HeadChanged: true}, nil
	}
	attempt, created, err := put(tx, request, digest, expectedHead)
	return Registration{Attempt: attempt, Created: created}, err
}

// put creates the reference after head in the
// original journal's transaction tx, registering removal's exact request.
func put(tx *taskdir.ControlTransaction, request contract.OperationRequest, digest string, head uint64) (checkpointcontract.CheckpointRemovalReference, bool, error) {
	sequence, err := checkpointcontract.NextCheckpointRemovalSequence(head)
	if err != nil {
		return checkpointcontract.CheckpointRemovalReference{}, false, err
	}
	attempt := checkpointcontract.CheckpointRemovalReference{
		SchemaVersion: task.SchemaVersion, CheckpointID: request.Subject.ID, Sequence: sequence,
		OperationID: request.OperationID, RequestSHA256: digest,
	}
	if err = checkpointcontract.ValidateCheckpointRemovalReference(attempt, request, digest); err != nil {
		return checkpointcontract.CheckpointRemovalReference{}, false, err
	}
	name := cpremoval.AttemptName(sequence)
	created, err := tx.Put(name, attempt)
	if err != nil {
		return checkpointcontract.CheckpointRemovalReference{}, false, err
	}
	return attempt, created, tx.Verify(name, attempt)
}

// requireRegisteredAttemptTx authenticates attempt against the complete
// registered inventory; an unregistered or different attempt is refused.
// Read inventories the removal namespace. Every
// family-shaped name must be canonical, attempts must be exactly 1..N, and a
// receipt must close a registered attempt; anything else is an evidence fault.
func Read(tx *taskdir.ControlTransaction, checkpointID string) ([]checkpointcontract.CheckpointRemovalReference, error) {
	names, err := tx.RecordNames()
	if err != nil {
		return nil, err
	}
	head, err := cpremoval.Inventory(names)
	if err != nil {
		return nil, tx.Refuse(err)
	}
	attempts := make([]checkpointcontract.CheckpointRemovalReference, 0, head)
	for sequence := uint64(1); sequence <= head; sequence++ {
		attempt, readErr := readCheckpointRemovalAttemptTx(tx, sequence)
		if readErr != nil {
			return nil, wrecord.Require(tx, readErr)
		}
		attempts = append(attempts, attempt)
	}
	if err = checkpointcontract.ValidateCheckpointRemovalReferences(checkpointID, attempts); err != nil {
		return nil, wrecord.Refuse(tx, err)
	}
	return attempts, nil
}

func readCheckpointRemovalAttemptTx(tx *taskdir.ControlTransaction, sequence uint64) (checkpointcontract.CheckpointRemovalReference, error) {
	name := cpremoval.AttemptName(sequence)
	var attempt checkpointcontract.CheckpointRemovalReference
	if err := tx.Read(name, &attempt); err != nil {
		return checkpointcontract.CheckpointRemovalReference{}, wrecord.ClassifyRead(err)
	}
	if attempt.Sequence != sequence {
		return checkpointcontract.CheckpointRemovalReference{}, tx.Refuse(errors.Join(task.ErrEvidenceFault, taskfault.ErrIdentityMismatch))
	}
	if err := tx.Verify(name, attempt); err != nil {
		return checkpointcontract.CheckpointRemovalReference{}, err
	}
	return attempt, nil
}
