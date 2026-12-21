package obligation

import (
	"errors"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	usepolicy "github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/reservation"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/sequencekey"
)

const (
	capturePurposeRecordPrefix    = "capture-purpose-"
	captureObligationRecordPrefix = "capture-obligation-"
)

// CapturePurpose returns the canonical operation-purpose record name for one
// reservation sequence. The application uses this name to associate the
// single capture operation with its durable obligation.
func CapturePurpose(sequence uint64) string {
	return sequencekey.Name(capturePurposeRecordPrefix, sequence, ".json")
}

func Name(sequence uint64) string {
	return sequencekey.Name(captureObligationRecordPrefix, sequence, ".json")
}

// Owns reports whether the name belongs to the coordination records excluded from capture inventory.
func Owns(name string) bool {
	return strings.HasPrefix(name, capturePurposeRecordPrefix) || strings.HasPrefix(name, captureObligationRecordPrefix)
}

func ValidatePublication(reservation usecontract.Reservation, workspaceID string, subject usecontract.Subject, budgetNanos int64) error {
	if budgetNanos <= 0 {
		return taskfault.ErrIdentityMismatch
	}
	return errors.Join(usepolicy.Validate(reservation, workspaceID, reservation.Sequence), usecontract.ValidateSubject(subject))
}

func Validate(record usecontract.CaptureObligation, workspaceID string, sequence uint64) error {
	if record.SchemaVersion != task.SchemaVersion || record.WorkspaceID != workspaceID || record.Sequence != sequence || record.BudgetNanos <= 0 {
		return taskfault.ErrIdentityMismatch
	}
	if err := recordid.ValidateTaskID(record.WorkspaceID); err != nil {
		return err
	}
	if err := usecontract.ValidateSubject(record.Subject); err != nil {
		return err
	}
	if record.Predecessor != nil {
		return usecontract.ValidateSubject(*record.Predecessor)
	}
	return nil
}
