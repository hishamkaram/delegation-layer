package migration

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/processid"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func PredecessorProcess(record Record) (processid.Identity, error) {
	if record.LegacyPID <= 0 || record.LegacyProcessStart == "" {
		return processid.Identity{}, fmt.Errorf("%w: private migration journal lacks a predecessor process identity", protocol.ErrPrivateSupervisorMigrationRequired)
	}
	return processid.Identity{PID: record.LegacyPID, StartToken: record.LegacyProcessStart}, nil
}

func ValidatePending(pending Record, legacyBinding supervisorref.SupervisorRef, bindingFound bool, currentBinding supervisorref.SupervisorRef, current, currentRef DaemonIdentity) error {
	if !MatchesCurrent(pending.Successor, current, currentRef) {
		return fmt.Errorf("%w: pending migration targets a different daemon installation", protocol.ErrPrivateSupervisorMigrationRequired)
	}
	if !LogicalIdentityPresent(pending.Successor) && (!bindingFound || !supervisorref.SameSupervisorIdentity(legacyBinding, currentBinding)) {
		return fmt.Errorf("%w: legacy migration journal lacks a verified logical successor binding", protocol.ErrPrivateSupervisorMigrationRequired)
	}
	if !PredecessorMatches(pending, legacyBinding) {
		return fmt.Errorf("%w: pending migration has a different logical predecessor binding", protocol.ErrPrivateSupervisorMigrationRequired)
	}
	return nil
}

// A stopped migration may already have published the successor's daemon
// identity before its logical binding is recovered. Preserve that replay.
func PredecessorMatches(pending Record, binding supervisorref.SupervisorRef) bool {
	return !LogicalIdentityPresent(pending.Legacy) || MatchesBinding(pending.Legacy, binding) ||
		pending.LegacyStopped && MatchesBinding(pending.Successor, binding)
}
