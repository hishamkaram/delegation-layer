package pueue

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/configrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/managedconfig"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/provision"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoveryconfig"
	"github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryalias"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryfault"
	"github.com/hishamkaram/delegation-layer/internal/pueue/schedulingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/socketpath"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func ensurePrivateConfigContext(ctx context.Context, stateRoot string, resolution pathcontext.Context, guard PrivateGenerationGuard, callbackRunner ...string) (configPath, base string, resultErr error) {
	if err := refusePendingPrivateUpgrade(stateRoot); err != nil {
		return "", "", err
	}
	base = filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	if err := provision.Base(base); err != nil {
		return "", "", err
	}
	if err := provision.LockFile(base, privateTaskObservationLockName); err != nil {
		return "", "", err
	}
	configPath = filepath.Join(base, "pueue.yml")
	if err := privatepath.RejectSymlinks(configPath); err != nil {
		return "", "", err
	}
	if _, err := os.Stat(configPath); err == nil {
		if err = validateExistingPrivateConfig(ctx, stateRoot, configPath, base, resolution, guard); err != nil {
			return "", "", err
		}
		return configPath, base, nil
	} else if !prooferr.DecisionIs(err, os.ErrNotExist) {
		return "", "", fmt.Errorf("%w: inspect private supervisor config: %w", protocol.ErrConfiguration, err)
	}
	configSource, err := managedconfig.ForResolution(base, resolution, callbackRunner...)
	if err != nil {
		return "", "", err
	}

	// Record bootstrap intent before exposing the config. If the process dies
	// after this point, the next private bind can distinguish its own partial
	// bootstrap from an unowned config-only state root.
	if err := guardPrivateGeneration(ctx, stateRoot, guard, func() error {
		absent, err := incompletePrivateConfigGenerationAbsent(stateRoot, base)
		if err != nil {
			return recoveryfault.Migration("state_unreadable", prooferr.Classify(protocol.ErrBinding, err))
		}
		if !absent {
			return recoveryfault.Migration("state_unreadable", protocol.ErrBinding)
		}
		if err := markPrivateBootstrapPendingWithinCommit(ctx, stateRoot); err != nil {
			return err
		}
		return configrecord.Create(configPath, base, configSource)
	}); err != nil {
		return "", "", err
	}
	if err := provision.EnsureRuntime(configPath, base, resolution); err != nil {
		return "", "", err
	}
	return configPath, base, nil
}

func validateExistingPrivateConfig(ctx context.Context, stateRoot, configPath, base string, resolution pathcontext.Context, guard PrivateGenerationGuard) error {
	if validateErr := provision.EnsureRuntime(configPath, base, resolution); validateErr != nil {
		repaired, repairErr := repairIncompletePrivateConfig(ctx, stateRoot, configPath, base, resolution, validateErr, guard)
		if repairErr != nil {
			return repairErr
		}
		if !repaired {
			return validateErr
		}
		if validateErr = provision.EnsureRuntime(configPath, base, resolution); validateErr != nil {
			return validateErr
		}
	}
	pending, err := bootstraprecord.LegacyPending(stateRoot)
	if err != nil || !pending {
		return err
	}
	// A replacement rename may have succeeded before its final directory
	// barrier reported failure. Re-establish durability before launch.
	return recordfile.Acknowledge(base)
}

func repairIncompletePrivateConfig(ctx context.Context, stateRoot, configPath, base string, resolution pathcontext.Context, validationErr error, guard PrivateGenerationGuard) (bool, error) {
	if !errors.Is(validationErr, socketpath.ErrTooLong) {
		return false, nil
	}
	pending, err := bootstraprecord.LegacyPending(stateRoot)
	if err != nil || !pending {
		return false, err
	}
	current, err := recordfile.Read(configPath, protocol.MaxControlBytes)
	if err != nil {
		return false, err
	}
	callbackRunner, matches, parseErr := managedconfig.LegacyRunner(current, base)
	if parseErr != nil || !matches {
		return false, parseErr
	}
	repaired := false
	err = guardPrivateGeneration(ctx, stateRoot, guard, func() error {
		authorized, authorizationErr := incompletePrivateConfigRepairAuthorized(stateRoot, base)
		if authorizationErr != nil || !authorized {
			return authorizationErr
		}
		replacement, replacementErr := managedconfig.ForResolution(base, resolution, callbackRunner)
		if replacementErr != nil {
			return replacementErr
		}
		if bytes.Equal(current, []byte(replacement)) {
			return nil
		}
		if replaceErr := recordfile.Replace(base, configPath, ".private-config-", "incomplete private supervisor config", []byte(replacement), true); replaceErr != nil {
			return replaceErr
		}
		repaired = true
		return nil
	})
	return repaired, err
}

func incompletePrivateConfigRepairAuthorized(stateRoot, base string) (bool, error) {
	generationAbsent, err := incompletePrivateConfigGenerationAbsent(stateRoot, base)
	if err != nil || !generationAbsent {
		return false, err
	}
	recoveryAbsent, err := incompletePrivateConfigRecoveryAbsent(stateRoot)
	if err != nil || !recoveryAbsent {
		return false, err
	}
	return provision.RuntimeAbsent(base)
}

func incompletePrivateConfigGenerationAbsent(stateRoot, base string) (bool, error) {
	if _, found, err := identityrecord.ReadDaemon(base); err != nil || found {
		return false, err
	}
	if _, found, err := bindingrecord.Read(stateRoot); err != nil || found {
		return false, err
	}
	if pending, err := generationhistory.Pending(stateRoot); err != nil || pending {
		return false, err
	}
	if _, present, err := identityrecord.ReadPublication(stateRoot); err != nil || present {
		return false, err
	}
	if _, present, err := migrationhistory.Read(base); err != nil || present {
		return false, err
	}
	return true, nil
}

func incompletePrivateConfigRecoveryAbsent(stateRoot string) (bool, error) {
	if present, err := recoveryalias.Present(stateRoot); err != nil || present {
		return false, err
	}
	if present, err := recoveryconfig.ArtifactsPresent(stateRoot); err != nil || present {
		return false, err
	}
	if _, err := recordfile.Read(schedulingrecord.Path(stateRoot), protocol.MaxControlBytes); err == nil {
		return false, nil
	} else if !prooferr.DecisionIs(err, os.ErrNotExist) {
		return false, err
	}
	return true, nil
}
