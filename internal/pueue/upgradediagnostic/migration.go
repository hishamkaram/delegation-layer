package upgradediagnostic

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
)

type MigrationFacts struct {
	predecessorShutdown *PredecessorShutdown
	Stage               MigrationStage
	Fault               Fault
	birth               bool
}

func Complete(birth bool) MigrationFacts {
	return MigrationFacts{Stage: CompletionRecorded, birth: birth}
}

func Pending(pending migration.Record) MigrationFacts {
	generation := pending.UpgradeGeneration
	observedMigration := MigrationFacts{
		Stage: TargetPrepared,
		predecessorShutdown: &PredecessorShutdown{
			Requested:    pending.LegacyShutdownRequested,
			Dispatched:   pending.LegacyShutdownDispatched,
			Acknowledged: pending.LegacyShutdownAcknowledged,
			Stopped:      pending.LegacyStopped,
		},
	}
	if generation.AcceptedStart {
		observedMigration.Stage = SuccessorStartAccepted
		observedMigration.birth = generation.SuccessorPID > 0
	}
	return observedMigration
}
