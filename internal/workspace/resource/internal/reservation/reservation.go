// Package reservation validates managed uses and decides replay or advancement of the head.
package reservation

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
)

const Aborted = "aborted-not-launched"

func Matches(record usecontract.Reservation, workspaceID string, sequence uint64) bool {
	return sequence != 0 && record.SchemaVersion == task.SchemaVersion && record.WorkspaceID == workspaceID && record.Sequence == sequence
}

func Validate(record usecontract.Reservation, workspaceID string, sequence uint64) error {
	if !Matches(record, workspaceID, sequence) {
		return taskfault.ErrIdentityMismatch
	}
	return usecontract.ValidateSubject(record.Subject)
}

func ValidateClosure(closed usecontract.ReservationClosed, workspaceID string) error {
	if closed.SchemaVersion != task.SchemaVersion || closed.WorkspaceID != workspaceID || closed.Sequence == 0 {
		return taskfault.ErrIdentityMismatch
	}
	switch closed.Disposition {
	case "captured", "unavailable", Aborted, "operation-completed":
	default:
		return taskfault.ErrIdentityMismatch
	}
	if closed.CaptureID != "" {
		return recordid.ValidateTaskID(closed.CaptureID)
	}
	return nil
}

func MatchClosure(closed usecontract.ReservationClosed, current usecontract.Reservation) error {
	if closed.WorkspaceID != current.WorkspaceID || closed.Sequence != current.Sequence {
		return errors.Join(task.ErrEvidenceFault, taskfault.ErrIdentityMismatch)
	}
	return nil
}

// Next returns the replayed or next reservation, or the refusal for this head.
// A nil closure means the current reservation is still open.
func Next(current usecontract.Reservation, closed *usecontract.ReservationClosed, subject usecontract.Subject) (usecontract.Reservation, bool, error) {
	if closed == nil {
		if current.Subject == subject {
			return current, false, nil
		}
		return usecontract.Reservation{}, false, contract.ErrBusy
	}
	if err := MatchClosure(*closed, current); err != nil {
		return usecontract.Reservation{}, false, err
	}
	if current.Sequence == ^uint64(0) {
		return usecontract.Reservation{}, false, task.ErrEvidenceFault
	}
	return usecontract.Reservation{SchemaVersion: task.SchemaVersion, WorkspaceID: current.WorkspaceID, Sequence: current.Sequence + 1, Subject: subject}, true, nil
}
