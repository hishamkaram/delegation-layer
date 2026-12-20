package pueue

import (
	"context"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/controlpin"
	migrationrecord "github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationjournal"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// PrivateGenerationGuard owns current resident authority for canonical
// publication and the runtime's pure shutdown-admission claim.
// Implementations invoke commit synchronously, at most once, and return its
// error. The callback contains only those writes or that claim, never native
// Start, orchestration, or another generation guard. An admitted exact shutdown
// still consumes the live bootstrap scope at owner.Start; its journal writes
// recheck this grant. Infrastructure retains the grant through callback drain.
type PrivateGenerationGuard interface {
	GuardPrivateGenerationCommit(ctx context.Context, operationRoot string, commit func() error) error
}

func guardPrivateGeneration(ctx context.Context, root string, guard PrivateGenerationGuard, commit func() error) error {
	if ctx == nil {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if guard == nil {
		return ErrInfrastructureOwnerRequired
	}
	return guard.GuardPrivateGenerationCommit(ctx, root, commit)
}

// The unguarded canonical publisher also serves exact pending-body replay and
// migration completion's larger transaction. Never call a guarded wrapper from
// a commit callback: the resident authority's commit lock is non-reentrant.
func publishPrivateDaemonIdentityContext(ctx context.Context, base string, binding supervisorref.SupervisorRef, guard PrivateGenerationGuard) error {
	return guardPrivateGeneration(ctx, filepath.Dir(base), guard, func() error {
		return commitPrivateDaemonIdentity(base, binding)
	})
}

func commitPrivateDaemonIdentity(base string, binding supervisorref.SupervisorRef) error {
	if err := publishPrivateDaemonIdentity(base, binding); err != nil {
		return err
	}
	if root, private := supervisorroot.ForConfig(binding.ConfigPath); private {
		return clearPrivateBootstrapPending(root)
	}
	return nil
}

func publishPrivateMigrationStateContext(ctx context.Context, base string, record migrationrecord.Record, guard PrivateGenerationGuard) error {
	current, found, err := migrationjournal.Read(base)
	if err != nil {
		return err
	}
	if found && current == record && record.UpgradeGeneration.OperationID == "" {
		return publishPrivateMigrationState(base, record)
	}
	return guardPrivateGeneration(ctx, filepath.Dir(base), guard, func() error {
		if record.UpgradeGeneration.OperationID != "" {
			pin, err := controlpin.Read(ctx, filepath.Dir(base))
			if err != nil {
				return err
			}
			if err = validatePrivateUpgradeMigration(ctx, pin, record); err != nil {
				return err
			}
		}
		writeErr := publishPrivateMigrationState(base, record)
		if record.UpgradeGeneration.OperationID != "" {
			return migrationjournal.SettleWrite(base, migrationrecord.Record{}, record, writeErr)
		}
		return writeErr
	})
}

func replacePrivateMigrationRecordContext(ctx context.Context, base string, expected, replacement migrationrecord.Record, guard PrivateGenerationGuard) error {
	return guardPrivateGeneration(ctx, filepath.Dir(base), guard, func() error {
		if expected.UpgradeGeneration.OperationID != "" || replacement.UpgradeGeneration.OperationID != "" {
			pin, err := controlpin.Read(ctx, filepath.Dir(base))
			if err != nil {
				return err
			}
			if err = validatePrivateUpgradeMigration(ctx, pin, expected); err != nil {
				return err
			}
			if err = validatePrivateUpgradeMigration(ctx, pin, replacement); err != nil {
				return err
			}
			if err = migrationrecord.ValidateProgress(expected, replacement); err != nil {
				return err
			}
		}
		writeErr := replacePrivateMigrationRecord(base, expected, replacement)
		if expected.UpgradeGeneration.OperationID != "" {
			return migrationjournal.SettleWrite(base, expected, replacement, writeErr)
		}
		return writeErr
	})
}

func replaceReconciledPrivateBindingContext(ctx context.Context, root string, before, candidate supervisorref.SupervisorRef, guard PrivateGenerationGuard) error {
	return guardPrivateGeneration(ctx, root, guard, func() error {
		return replaceReconciledPrivateBinding(root, before, candidate)
	})
}
