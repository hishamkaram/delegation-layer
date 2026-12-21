package migrationjournal

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

func ValidateReplacement(expected, replacement migration.Record) error {
	if expected.Legacy != replacement.Legacy || expected.Successor != replacement.Successor {
		return fmt.Errorf("%w: accepted private migration identities are immutable", protocol.ErrPrivateSupervisorMigrationRequired)
	}
	if expected.LegacyShutdownAcknowledged && (!replacement.LegacyShutdownAcknowledged || expected.LegacyPID != replacement.LegacyPID || expected.LegacyProcessStart != replacement.LegacyProcessStart) {
		return fmt.Errorf("%w: acknowledged predecessor shutdown is immutable", protocol.ErrPrivateSupervisorMigrationRequired)
	}
	return nil
}

func ValidateRetarget(expected migration.Record, successor migration.DaemonIdentity) error {
	if !migration.Retargetable(expected) || successor == expected.Legacy || !migration.LogicalIdentityPresent(successor) {
		return fmt.Errorf("%w: private migration cannot replace its accepted successor", protocol.ErrPrivateSupervisorMigrationRequired)
	}
	return nil
}
