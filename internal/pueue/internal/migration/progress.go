package migration

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

func ValidateProgress(before, after Record) error {
	u, v := before.UpgradeGeneration, after.UpgradeGeneration
	if u.Target != v.Target || u.OperationID != v.OperationID || u.LegacyBootID != v.LegacyBootID {
		return protocol.ErrBinding
	}
	if before.LegacyPID != 0 && (before.LegacyPID != after.LegacyPID || before.LegacyProcessStart != after.LegacyProcessStart) {
		return protocol.ErrBinding
	}
	if before.LegacyStopped && !after.LegacyStopped {
		return protocol.ErrBinding
	}
	return validatePrivateUpgradeSuccessorProgress(u, v)
}

func validatePrivateUpgradeSuccessorProgress(before, after UpgradeGeneration) error {
	if before.AcceptedStart && !after.AcceptedStart || before.Completed && !after.Completed {
		return protocol.ErrBinding
	}
	if before.SuccessorPID != 0 && (before.SuccessorPID != after.SuccessorPID || before.SuccessorProcessStart != after.SuccessorProcessStart || before.SuccessorBootID != after.SuccessorBootID) {
		return protocol.ErrBinding
	}
	return nil
}
