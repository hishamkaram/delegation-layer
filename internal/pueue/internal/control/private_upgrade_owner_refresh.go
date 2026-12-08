package control

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// ObservePrivateUpgradeStartStageWithLock reads the canonical current or exact
// upgrade and the stage of its successor Start. The caller owns retirement
// policy: SuccessorStartAccepted is an unfinished Start, including unknown
// birth; CompletionRecorded is a validated Start whose canonical cleanup tail
// is still retained. A completed or absent upgrade reports no stage. The
// actual bootstrap EX keeps these reads in one canonical transition scope.
func ObservePrivateUpgradeStartStageWithLock(ctx context.Context, root taskdir.RootPin, operation UpgradeOperationID) (observed PrivateUpgradeObservation, stage PrivateUpgradeMigrationStage, resultErr error) {
	if err := requireRuntimeRestartBootstrapEX(ctx, root.Root()); err != nil {
		return observed, "", err
	}
	defer func() { resultErr = errors.Join(resultErr, checkPrivateUpgradeRoot(ctx, root)) }()
	var found bool
	observed, found, resultErr = ObservePrivateUpgrade(ctx, root, operation)
	if resultErr != nil || observed.Completed {
		return observed, "", resultErr
	}
	if operation != "" && !found {
		return observed, "", ErrPrivateUpgradeNotRetained
	}
	migration, err := observePrivateUpgradeMigrationWithLock(ctx, root, observed, found)
	return observed, migration.stage, err
}

type privateUpgradeMigrationObservation struct {
	predecessorShutdown *PrivateUpgradePredecessorShutdown
	stage               PrivateUpgradeMigrationStage
	fault               PrivateUpgradeDiagnosticFault
	birth               bool
}

// This is the common canonical migration read for refresh eligibility and
// status. The publication fence remains the only source of recorded completion.
func observePrivateUpgradeMigrationWithLock(ctx context.Context, root taskdir.RootPin, observed PrivateUpgradeObservation, found bool) (privateUpgradeMigrationObservation, error) {
	pending, present, err := loadPrivateMigrationRecord(filepath.Join(root.Root(), privateSupervisorDirectory))
	if err != nil {
		// The loader returns the bare binding sentinel for a readable
		// record whose upgrade subjects disagree, and wraps read faults.
		if matchesExactUpgradeCause(err, ErrBinding) {
			return privateUpgradeMigrationObservation{fault: PrivateUpgradeTargetUnverified}, err
		}
		return privateUpgradeMigrationObservation{fault: PrivateUpgradeMigrationUnreadable}, err
	}
	if !found {
		// A valid ordinary migration is outside the upgrade fact. The loader
		// rejects an upgrade migration without its matching canonical drain.
		return privateUpgradeMigrationObservation{}, nil
	}
	if !present {
		if observed.Phase != UpgradeMigrating {
			return privateUpgradeMigrationObservation{stage: PrivateUpgradeMigrationAbsent}, nil
		}
		if err = requirePrivateUpgradeRecordedCompletion(ctx, root, observed.OperationID); err != nil {
			return privateUpgradeMigrationObservation{fault: PrivateUpgradeCompletionUnverified}, err
		}
		return privateUpgradeMigrationObservation{stage: PrivateUpgradeMigrationCompletionRecorded, birth: true}, nil
	}
	if err = validatePrivateUpgradeMigration(ctx, root, pending); err != nil {
		return privateUpgradeMigrationObservation{fault: PrivateUpgradeTargetUnverified}, err
	}
	generation := pending.UpgradeGeneration
	if generation.Completed {
		if err = requirePrivateUpgradePublishedCompletion(root, pending); err != nil {
			return privateUpgradeMigrationObservation{fault: PrivateUpgradeCompletionUnverified}, err
		}
		return privateUpgradeMigrationObservation{stage: PrivateUpgradeMigrationCompletionRecorded, birth: generation.SuccessorPID > 0}, nil
	}
	observedMigration := privateUpgradeMigrationObservation{
		stage: PrivateUpgradeMigrationTargetPrepared,
		predecessorShutdown: &PrivateUpgradePredecessorShutdown{
			Requested:    pending.LegacyShutdownRequested,
			Dispatched:   pending.LegacyShutdownDispatched,
			Acknowledged: pending.LegacyShutdownAcknowledged,
			Stopped:      pending.LegacyStopped,
		},
	}
	if generation.AcceptedStart {
		observedMigration.stage = PrivateUpgradeMigrationSuccessorStartAccepted
		observedMigration.birth = generation.SuccessorPID > 0
	}
	return observedMigration, nil
}

// Publication may commit history before removing migration and clearing Drain.
// Only the existing Complete owner may perform that final cleanup; this read
// proves the exact published completion without synthesizing Completed=true.
func requirePrivateUpgradeRecordedCompletion(ctx context.Context, root taskdir.RootPin, operation UpgradeOperationID) error {
	base := filepath.Join(root.Root(), privateSupervisorDirectory)
	history, _, err := loadPrivateMigrationHistory(base)
	if err != nil {
		return err
	}
	for _, record := range history.Migrations {
		if record.UpgradeGeneration.OperationID != operation {
			continue
		}
		if err := validatePrivateUpgradeMigration(ctx, root, record); err != nil {
			return err
		}
		return requirePrivateUpgradePublishedCompletion(root, record)
	}
	return ErrBinding
}

func requirePrivateUpgradePublishedCompletion(root taskdir.RootPin, record privateMigrationRecord) error {
	base := filepath.Join(root.Root(), privateSupervisorDirectory)
	complete, err := privateMigrationCompletionRecorded(root.Root(), base, record.UpgradeGeneration.Target, record)
	if err != nil || !complete {
		return errors.Join(ErrBinding, err)
	}
	return nil
}
