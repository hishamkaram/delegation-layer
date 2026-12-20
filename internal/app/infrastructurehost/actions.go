package infrastructurehost

import (
	"context"
	"os"
	"runtime/debug"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/ownerendpoint"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/preparationworker"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/savedbinding"
	supervisorbinding "github.com/hishamkaram/delegation-layer/internal/supervisor/binding"
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	supervisorcontinuation "github.com/hishamkaram/delegation-layer/internal/supervisor/continuation"
	supervisorcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/control"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	installedrunner "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/runner"
	supervisorprivateadmission "github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"
)

func (h Host) EnsureOwnRoot(ctx context.Context, operation infrastructure.Operation, selected infralaunch.LaunchContext, guards infrastructure.ResidentGuards, wait infrastructure.DaemonWaitOwner) (infradisposition.Disposition, error) {
	result := preparationworker.Run(ctx, selected, func(accepted infralaunch.LaunchContext) preparationworker.Result {
		disposition, err := h.ensureOwnRoot(ctx, operation, accepted, guards, wait)
		return preparationworker.Result{Disposition: disposition, Err: err}
	})
	return result.Disposition, result.Err
}

func (h Host) PrepareContinuation(ctx context.Context, operation infrastructure.Operation, selected infralaunch.LaunchContext, source infrabinding.SavedBindingSource, guards infrastructure.ResidentGuards, wait infrastructure.DaemonWaitOwner) (infradisposition.Disposition, error) {
	result := preparationworker.Run(ctx, selected, func(accepted infralaunch.LaunchContext) preparationworker.Result {
		disposition, err := h.prepareContinuation(ctx, operation, accepted, source, guards, wait)
		return preparationworker.Result{Disposition: disposition, Err: err}
	})
	return result.Disposition, result.Err
}

func (h Host) RecoverSaved(ctx context.Context, operation infrastructure.Operation, selected infralaunch.LaunchContext, source infrabinding.SavedBindingSource, guards infrastructure.ResidentGuards, wait infrastructure.DaemonWaitOwner) (infradisposition.Disposition, error) {
	result := preparationworker.Run(ctx, selected, func(accepted infralaunch.LaunchContext) preparationworker.Result {
		disposition, err := h.recoverSaved(ctx, operation, accepted, source, guards, wait)
		return preparationworker.Result{Disposition: disposition, Err: err}
	})
	return result.Disposition, result.Err
}

func (h Host) MigrateOwnRoot(ctx context.Context, operation infrastructure.Operation, selected infralaunch.LaunchContext, guards infrastructure.ResidentGuards, wait infrastructure.DaemonWaitOwner) (infradisposition.Disposition, infrapreparation.ManualMigrationReport, error) {
	result := preparationworker.Run(ctx, selected, func(accepted infralaunch.LaunchContext) preparationworker.Result {
		disposition, report, err := h.migrateOwnRoot(ctx, operation, accepted, guards, wait)
		return preparationworker.Result{Disposition: disposition, Report: report, Err: err}
	})
	return result.Disposition, result.Report, result.Err
}

// Host is fixed application composition, never a Dependencies override.
// supervisor/infrastructure owns native authority and serving lifetime;
// this host supplies application policy and installed-runner validation.

var _ infrastructure.EntryHost = Host{}

func (Host) ValidateRunner(ctx context.Context, root, runner string, image *debug.BuildInfo) error {
	if ctx == nil {
		return os.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !installedrunner.ManagedRunnerBuildInfo(image) {
		return infraorigin.ErrIdentity
	}
	if err := ownerendpoint.Validate(root); err != nil {
		return err
	}
	selected, err := installedrunner.ResolveRunner(runner, "")
	if err != nil {
		return err
	}
	if selected != runner {
		return infraorigin.ErrIdentity
	}
	return ctx.Err()
}

func (h Host) ensureOwnRoot(ctx context.Context, operation infrastructure.Operation, selected infralaunch.LaunchContext, guards infrastructure.ResidentGuards, wait infrastructure.DaemonWaitOwner) (disposition infradisposition.Disposition, resultErr error) {
	preparation, err := h.openPreparation(ctx, operation, selected, guards, wait)
	defer func() {
		disposition = preparation.disposition()
		resultErr = preparation.close(resultErr)
	}()
	if err != nil {
		return infradisposition.Disposition{}, err
	}
	client, prepareErr := supervisorprivateadmission.PreparePrivateAdmissionSupervisorContext(ctx, preparation.lookup, preparation.store, preparation.options)
	if client != nil && prepareErr == nil {
		preparation.observation.RecordReady()
	}
	return infradisposition.Disposition{}, supervisorprivateadmission.ClosePrivateAdmissionTransition(client, prepareErr)
}

// The predecessor metadata owns the original binding. Canonical generation
// resolution owns its successor; this fixed host borrows resident authority
// while preparing that successor and never rewrites the predecessor.
func (h Host) prepareContinuation(ctx context.Context, operation infrastructure.Operation, selected infralaunch.LaunchContext, source infrabinding.SavedBindingSource, guards infrastructure.ResidentGuards, wait infrastructure.DaemonWaitOwner) (disposition infradisposition.Disposition, resultErr error) {
	preparation, err := h.openPreparation(ctx, operation, selected, guards, wait)
	defer func() {
		disposition = preparation.disposition()
		resultErr = preparation.close(resultErr)
	}()
	if err != nil {
		return infradisposition.Disposition{}, err
	}
	original, err := supervisorcontrol.ReadTaskMetadataSupervisor(ctx, preparation.store, source)
	if err != nil {
		return infradisposition.Disposition{}, err
	}
	options := supervisorconfiguration.ContinuationOptions{
		Options: preparation.options, InitialExecutable: preparation.lookup.InitialExecutable,
		Environment: preparation.lookup.Environment, OpenStore: h.stores.OpenNative,
	}
	successor, err := supervisorcontinuation.RebindContinuation(ctx, preparation.store.Root, original, options)
	if err != nil {
		return infradisposition.Disposition{}, err
	}
	successor, err = supervisorcontinuation.PrepareContinuationSuccessor(ctx, preparation.store.Root, successor, options)
	if err != nil {
		return infradisposition.Disposition{}, err
	}
	client, preparationErr := supervisorbinding.RecoverPrivateClient(ctx, preparation.store, successor, preparation.options, preparation.lookup)
	if client != nil && preparationErr == nil {
		preparation.observation.RecordReady()
	}
	return infradisposition.Disposition{}, supervisorprivateadmission.ClosePrivateAdmissionTransition(client, preparationErr)
}

func (h Host) recoverSaved(ctx context.Context, operation infrastructure.Operation, selected infralaunch.LaunchContext, source infrabinding.SavedBindingSource, guards infrastructure.ResidentGuards, wait infrastructure.DaemonWaitOwner) (disposition infradisposition.Disposition, resultErr error) {
	preparation, err := h.openPreparation(ctx, operation, selected, guards, wait)
	defer func() {
		disposition = preparation.disposition()
		resultErr = preparation.close(resultErr)
	}()
	if err != nil {
		return infradisposition.Disposition{}, err
	}
	saved, err := savedbinding.Resolve(ctx, preparation.store, source)
	if err != nil {
		return infradisposition.Disposition{}, err
	}
	client, recoveryErr := supervisorbinding.RecoverPrivateClient(ctx, preparation.store, saved, preparation.options, preparation.lookup)
	if client != nil && recoveryErr == nil {
		preparation.observation.RecordReady()
	}
	return infradisposition.Disposition{}, supervisorprivateadmission.ClosePrivateAdmissionTransition(client, recoveryErr)
}

// The accepted operation owns executable selection. This fixed host runs the
// same canonical migration as the CLI with its resident guards, not a new
// migration protocol or an application Dependencies override.
func (h Host) migrateOwnRoot(ctx context.Context, operation infrastructure.Operation, selected infralaunch.LaunchContext, guards infrastructure.ResidentGuards, wait infrastructure.DaemonWaitOwner) (disposition infradisposition.Disposition, report infrapreparation.ManualMigrationReport, resultErr error) {
	preparation, err := h.openPreparation(ctx, operation, selected, guards, wait)
	defer func() {
		disposition = preparation.disposition()
		resultErr = preparation.close(resultErr)
	}()
	if err != nil {
		return infradisposition.Disposition{}, report, err
	}
	if h.migration == nil {
		return infradisposition.Disposition{}, report, os.ErrInvalid
	}
	report, resultErr = h.migration.MigrateOwn(ctx, preparation.store, preparation.lookup, preparation.options, preparation.observation)
	return infradisposition.Disposition{}, report, resultErr
}
