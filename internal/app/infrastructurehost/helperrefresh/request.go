package helperrefresh

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/preparationfailure"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	installedrunner "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/runner"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/ownerstatus"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

// The application owns one missing-helper refresh for admission or explicit
// migration. Serving release retains the old owner's daemon Wait custody;
// effects keep their existing record, producer and process-observation owners.
type Effects interface {
	ReadArtifacts(context.Context, infrastartup.StartupReference) (infrastartup.Artifacts, error)
	ReleaseServing(context.Context, infrastartup.StartupReference) (ownerstatus.OwnerStopResult, error)
	EstablishReplacement(context.Context) (infrapreparation.EstablishedOwner, error)
	Request(context.Context, infrapreparation.EstablishedOwner) (infrapreparation.PreparationOutcome, error)
	WaitProcessClosed(context.Context, infrastartup.StartupReference) error
}

func Request(ctx context.Context, initial infrastartup.InitialOperation, established infrapreparation.EstablishedOwner, effects Effects) (infrapreparation.PreparationOutcome, error) {
	var retired infrastartup.StartupReference
	refreshable := initial.Kind == "" || initial.Kind == infrastartup.InitialEnsureOwn || initial.Kind == infrastartup.InitialMigrateOwn
	if refreshable && established.InitialResultFor == (infrastartup.StartupReference{}) {
		var err error
		established, retired, err = refreshInfrastructurePreparationOwner(ctx, established, effects)
		if err != nil {
			return infrapreparation.PreparationOutcome{}, err
		}
	}
	outcome, err := effects.Request(ctx, established)
	// A refusal can leave D1 live, with A correctly retaining its actual Wait.
	// Only a migrated report requires this command to observe A's process closure.
	if retired != (infrastartup.StartupReference{}) && outcome.Report.State == infrapreparation.ManualMigrationMigrated {
		err = errors.Join(err, effects.WaitProcessClosed(ctx, retired))
	}
	return outcome, errors.Join(preparationfailure.OutcomeError(outcome), err)
}

func refreshInfrastructurePreparationOwner(ctx context.Context, established infrapreparation.EstablishedOwner, effects Effects) (infrapreparation.EstablishedOwner, infrastartup.StartupReference, error) {
	missing, helperErr := infrastructureOwnerHelperMissing(ctx, established.Owner, effects)
	if !missing {
		if helperErr != nil {
			return infrapreparation.EstablishedOwner{}, infrastartup.StartupReference{}, helperErr
		}
		return established, infrastartup.StartupReference{}, nil
	}
	released, err := effects.ReleaseServing(ctx, established.Owner)
	if err != nil {
		return infrapreparation.EstablishedOwner{}, infrastartup.StartupReference{}, errors.Join(helperErr, err)
	}
	if released.State == ownerstatus.OwnerStopBusy {
		return infrapreparation.EstablishedOwner{}, infrastartup.StartupReference{}, infraprotocol.ErrOwnerBusy
	}
	if released.Startup != established.Owner || released.State != ownerstatus.OwnerServingReleased {
		return infrapreparation.EstablishedOwner{}, infrastartup.StartupReference{}, infraorigin.ErrIdentity
	}
	retired := established.Owner
	replacement, err := effects.EstablishReplacement(ctx)
	if err != nil {
		return infrapreparation.EstablishedOwner{}, infrastartup.StartupReference{}, err
	}
	if err = replacement.Validate(); err != nil {
		return infrapreparation.EstablishedOwner{}, infrastartup.StartupReference{}, err
	}
	if replacement.InitialResultFor == (infrastartup.StartupReference{}) {
		// A concurrent O2 may win the one election. Contact it only after its
		// helper is checked; another missing helper never permits a second release.
		if _, err = infrastructureOwnerHelperMissing(ctx, replacement.Owner, effects); err != nil {
			return infrapreparation.EstablishedOwner{}, infrastartup.StartupReference{}, err
		}
	}
	return replacement, retired, nil
}

func infrastructureOwnerHelperMissing(ctx context.Context, owner infrastartup.StartupReference, effects Effects) (bool, error) {
	artifacts, err := effects.ReadArtifacts(ctx, owner)
	if err != nil {
		// Missing canonical records are not proof of a missing installed helper.
		return false, err
	}
	_, err = installedrunner.ResolveRunner(artifacts.Runner, "")
	return task.RecordAbsent(err), err
}
