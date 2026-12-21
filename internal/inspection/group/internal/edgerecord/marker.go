package edgerecord

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

const Prefix = "migration-"

func New(rootID string, legacy, successor grouprecord.GroupRequestRecord) (grouprecord.GroupMigrationRecord, error) {
	legacyBytes, legacyErr := controlrecord.MarshalCanonical(legacy)
	successorBytes, successorErr := controlrecord.MarshalCanonical(successor)
	if legacyErr != nil {
		return grouprecord.GroupMigrationRecord{}, legacyErr
	}
	if successorErr != nil {
		return grouprecord.GroupMigrationRecord{}, successorErr
	}
	return grouprecord.GroupMigrationRecord{
		SchemaVersion:   task.SchemaVersion,
		RootID:          rootID,
		LegacySHA256:    taskdigest.ComputeSHA256(legacyBytes),
		SuccessorSHA256: taskdigest.ComputeSHA256(successorBytes),
		Successor:       successor,
	}, nil
}

func PendingName(successorSHA256 string) string {
	return Prefix + successorSHA256[:32] + ".json"
}

func Validate(record grouprecord.GroupMigrationRecord, rootID string, legacy grouprecord.GroupRequestRecord) error {
	if record.SchemaVersion != task.SchemaVersion || record.RootID != rootID ||
		taskdigest.ValidateSHA256(record.LegacySHA256) != nil || taskdigest.ValidateSHA256(record.SuccessorSHA256) != nil {
		return errors.New("invalid migration marker")
	}
	if record.LegacySHA256 != Digest(legacy) {
		return errors.New("migration marker legacy binding does not match its source")
	}
	if err := grouprecord.ValidateStoredGroupRequest(record.Successor, rootID); err != nil {
		return err
	}
	if record.SuccessorSHA256 != Digest(record.Successor) {
		return errors.New("migration marker successor binding does not match its digest")
	}
	return nil
}

func Digest(record grouprecord.GroupRequestRecord) string {
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		return ""
	}
	return taskdigest.ComputeSHA256(data)
}
