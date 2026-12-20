package ownerrefresh

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/routingpin"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/upgradereplay"

	infraclient "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/client"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradediagnostic"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/ownerstatus"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	ownershutdown "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/shutdown"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	installedrunner "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/runner"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

const SuccessorStartAccepted = "owner_refresh_successor_start_accepted"

// Decision is the routing decision for the current serving owner.
type Decision int

const (
	// Keep contacts the current owner without retirement.
	Keep Decision = iota
	// Explicit is an explicit request while the owner
	// already runs the selected runner; retirement gains no helper.
	Explicit
	// Needed replaces a missing or different helper.
	Needed
)

// Retires decides whether a refresh may retire the serving
// owner. An unfinished accepted Start always refuses because that owner may be
// its sole Wait. During a recorded completion tail the owner that started the
// successor still holds its Wait; an explicit refresh that gains no helper
// keeps it, so the same owner finishes the tail and restart custody stays with
// the serving resident. A needed helper replacement remains allowed there.
func Retires(stage upgradediagnostic.MigrationStage, refresh Decision) (bool, error) {
	switch {
	case stage == upgradediagnostic.SuccessorStartAccepted:
		return false, &upgradestate.PrivateUpgradeError{ReasonCode: SuccessorStartAccepted, Err: upgradestate.ErrPrivateUpgradePending}
	case refresh == Keep:
		return false, nil
	case stage == upgradediagnostic.CompletionRecorded && refresh == Explicit:
		return false, nil
	default:
		return true, nil
	}
}

// Retirement policy stays outside canonical control. Eligibility and serving
// release share bootstrap EX; establishment and v5 contact happen after unlock.
// An exact completed operation replays before inspecting any current Start.
// released reports whether the owner's serving was actually released; a kept
// owner remains the contact for this request.
func Release(ctx context.Context, reader *taskdir.ReadOnlyStore, pin taskdir.RootPin, operation infraupgrade.UpgradeOperationID, owner infrastartup.StartupReference, refresh Decision) (observed upgradestate.PrivateUpgradeObservation, released, terminal bool, resultErr error) {
	terminal = true
	resultErr = pueue.WithExistingBootstrapLockContext(ctx, reader.Root(), func(locked context.Context) error {
		if err := routingpin.Require(locked, reader, pin); err != nil {
			return err
		}
		if operation != "" {
			var done bool
			var err error
			observed, done, err = upgradereplay.Observe(locked, pin, operation)
			if done || err != nil {
				return err
			}
		}
		var retire bool
		var err error
		observed, retire, err = EligibleWithLock(locked, pin, operation, refresh)
		if err != nil {
			return err
		}
		terminal = false
		if !retire {
			return nil
		}
		if err = releaseUpgradeServing(locked, reader, owner); err != nil {
			return err
		}
		released = true
		return nil
	})
	return observed, released, terminal, resultErr
}

// Canonical control owns accepted Start, including unknown birth. Apphost owns
// retirement policy; both refresh callers already hold the actual bootstrap EX.
func EligibleWithLock(ctx context.Context, pin taskdir.RootPin, operation infraupgrade.UpgradeOperationID, refresh Decision) (upgradestate.PrivateUpgradeObservation, bool, error) {
	observed, stage, err := pueue.ObservePrivateUpgradeStartStageWithLock(ctx, pin, upgradestate.UpgradeOperationID(operation))
	if err != nil {
		return observed, false, err
	}
	retire, err := Retires(stage, refresh)
	return observed, retire, err
}

func Required(ctx context.Context, reader *taskdir.ReadOnlyStore, owner infrastartup.StartupReference, currentRunner string, explicit bool) (Decision, error) {
	artifacts, err := infraclient.ReadOwnerArtifacts(ctx, reader, owner)
	if err != nil {
		return Keep, err
	}
	selected, err := installedrunner.ResolveRunner(artifacts.Runner, "")
	if task.RecordAbsent(err) {
		return Needed, nil
	}
	if err != nil {
		return Keep, err
	}
	switch {
	case selected != currentRunner:
		return Needed, nil
	case explicit:
		return Explicit, nil
	default:
		return Keep, nil
	}
}

func releaseUpgradeServing(ctx context.Context, reader *taskdir.ReadOnlyStore, owner infrastartup.StartupReference) error {
	released, err := ownershutdown.StopOwnerServingAt(ctx, reader, owner)
	if err != nil {
		return err
	}
	if released.Startup != owner {
		return infraorigin.ErrIdentity
	}
	if released.State != ownerstatus.OwnerServingReleased {
		return infraprotocol.ErrOwnerBusy
	}
	return nil
}
