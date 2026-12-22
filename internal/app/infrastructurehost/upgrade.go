package infrastructurehost

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/installedpair"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/upgrademetadata"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/drainstate"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/hostoptions"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/upgradereplay"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/upgraderesult"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	installselector "github.com/hishamkaram/delegation-layer/internal/installation/selector"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	supervisorgroup "github.com/hishamkaram/delegation-layer/internal/supervisor/group"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	supervisorprivateadmission "github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"
	supervisorscheduling "github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

var _ infrastructure.UpgradeHost = Host{}

// UpgradeOwnRoot is application composition over the canonical Drain/migration
// owners. The resident supplies authentication, commit guards and actual Wait
// custody. A control timeout never authorizes another daemon Start.
func (h Host) UpgradeOwnRoot(ctx context.Context, operation infrastructure.Operation, selected infralaunch.LaunchContext, request infraupgrade.UpgradeRequest, guards infrastructure.ResidentGuards, wait infrastructure.DaemonWaitOwner) (outcome infraupgrade.UpgradeOutcome, resultErr error) {
	outcome.Preflight.State = infraupgrade.UpgradePreflightPassed
	metadata, pin, err := upgrademetadata.Open(ctx, operation, selected, request)
	if err != nil {
		return outcome, err
	}
	defer func() { resultErr = errors.Join(resultErr, metadata.Close()) }()
	if request.Action == infraupgrade.UpgradeReadyCurrent {
		return h.readyCurrentUpgrade(ctx, operation, selected, request, guards, wait, pin)
	}
	if request.Action == infraupgrade.UpgradeComplete || request.Action == infraupgrade.UpgradeAbandon {
		observed, done, observeErr := upgradereplay.Exact(ctx, pin, request)
		if done || observeErr != nil {
			return upgraderesult.Project(observed, observeErr)
		}
	}
	if reason, pendingErr := drainstate.UnlinkedMigration(ctx, pin); pendingErr != nil || reason != "" {
		if pendingErr != nil {
			return outcome, pendingErr
		}
		outcome.Condition = infraupgrade.UpgradePending
		outcome.ReasonCode = reason
		return outcome, nil
	}
	// Normal opening establishes durability support. This happens only after
	// the passive subject/phase check, including for metadata-born residents.
	preparation, err := h.openPreparation(ctx, operation, selected, guards, wait)
	defer func() {
		outcome.Disposition = preparation.disposition()
		resultErr = preparation.close(resultErr)
	}()
	if err != nil {
		return outcome, err
	}
	return preparation.performUpgrade(ctx, pin, request, selected)
}

func (o *infrastructurePreparationOwner) performUpgrade(ctx context.Context, pin taskdir.RootPin, request infraupgrade.UpgradeRequest, selected infralaunch.LaunchContext) (infraupgrade.UpgradeOutcome, error) {
	var observed upgradestate.PrivateUpgradeObservation
	var ordinary bool
	err := pueue.WithExistingBootstrapLockContext(ctx, o.store.Root, func(locked context.Context) error {
		// Selection must see a competing completion that won the bootstrap lease.
		var err error
		ordinary, err = installedpair.Ordinary(locked, pin, request, selected)
		if err != nil || ordinary {
			return err
		}
		observed, err = o.upgradeLocked(locked, pin, request)
		return err
	})
	if err == nil && ordinary {
		return o.prepareOrdinaryUpgradeInspection(ctx, pin)
	}
	return upgraderesult.Project(observed, err)
}

func (o *infrastructurePreparationOwner) upgradeLocked(ctx context.Context, pin taskdir.RootPin, request infraupgrade.UpgradeRequest) (observed upgradestate.PrivateUpgradeObservation, resultErr error) {
	change, err := authorizeInstallation(pin, request, o.lookup.InitialExecutable)
	if err != nil {
		return observed, err
	}
	if change.Paused() {
		o.options.CoordinatedUpgrade = upgradestate.UpgradeOperationID(change.Operation)
	}
	if request.Action == infraupgrade.UpgradeComplete {
		// Authorization checks retained completed history before the current
		// drain. A stale Complete(A) must never advance an unrelated B.
		observed, err = o.authorizeUpgradeCompletion(ctx, pin, upgradestate.UpgradeOperationID(request.OperationID))
		if err != nil {
			return observed, err
		}
		if observed.Completed {
			return observed, nil
		}
	}
	if err = checkMigration(ctx, pin); err != nil {
		return observed, err
	}
	op := upgradestate.UpgradeOperationID(request.OperationID)
	switch request.Action {
	case infraupgrade.UpgradeBegin:
		return pueue.BeginCoordinatedUpgradeWithLock(ctx, pin, op, o.options)
	case infraupgrade.UpgradeCheck:
		return pueue.CheckPrivateUpgradeDrainWithLock(ctx, pin, op, o.options)
	case infraupgrade.UpgradeAbandon:
		return pueue.AbandonPrivateUpgradeWithLock(ctx, pin, op, o.options)
	case infraupgrade.UpgradeComplete:
	case infraupgrade.UpgradeEnsure, infraupgrade.UpgradePrepare:
		observed, err = o.beginAndAdvanceUpgrade(ctx, pin, request.Action)
	case infraupgrade.UpgradeReadyCurrent, infraupgrade.UpgradeStatus, infraupgrade.UpgradeCapabilities:
		return observed, upgradestate.ErrPrivateUpgradeOperation
	}
	if err != nil {
		return observed, err
	}
	if observed.Phase == upgradestate.UpgradeAwaitingInstallation {
		return observed, nil
	}
	return o.complete(ctx, pin, observed.OperationID)
}

func (o *infrastructurePreparationOwner) complete(ctx context.Context, pin taskdir.RootPin, id upgradestate.UpgradeOperationID) (upgradestate.PrivateUpgradeObservation, error) {
	client, observed, err := pueue.CompletePrivateUpgradeWithLock(ctx, pin, id, o.selectUpgradePair, o.options)
	if err == nil && observed.Completed {
		if client != nil {
			err = supervisorscheduling.EnsureOrdinarySchedulingWithBootstrapLock(ctx, o.store.Root, client)
		}
		if err == nil {
			err = o.completeUpgradeInspection(ctx, pin, observed.OperationID)
		}
	}
	return observed, supervisorprivateadmission.ClosePrivateAdmissionTransition(client, err)
}

func (o *infrastructurePreparationOwner) selectUpgradePair(ctx context.Context) (string, string, error) {
	if ctx == nil {
		return "", "", os.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	return installation.ResolvePrivateSupervisorExecutables(o.lookup)
}

func (o *infrastructurePreparationOwner) beginAndAdvanceUpgrade(ctx context.Context, pin taskdir.RootPin, action infraupgrade.UpgradeAction) (upgradestate.PrivateUpgradeObservation, error) {
	mode := upgradestate.UpgradeReactive
	if action == infraupgrade.UpgradePrepare {
		mode = upgradestate.UpgradeOperationRequired
	}
	observed, err := pueue.BeginPrivateUpgradeWithLock(ctx, pin, mode, o.options)
	if err != nil {
		return observed, err
	}
	return pueue.AdvancePrivateUpgradeDrainWithLock(ctx, pin, observed.OperationID, o.options)
}

func (o *infrastructurePreparationOwner) authorizeUpgradeCompletion(ctx context.Context, pin taskdir.RootPin, operation upgradestate.UpgradeOperationID) (upgradestate.PrivateUpgradeObservation, error) {
	observed, err := pueue.AuthorizePrivateUpgradeCompletionWithLock(ctx, pin, operation, o.options)
	if !drainstate.Incomplete(err) {
		return observed, err
	}
	observed, err = pueue.AdvancePrivateUpgradeDrainWithLock(ctx, pin, operation, o.options)
	if err != nil {
		return observed, err
	}
	return pueue.AuthorizePrivateUpgradeCompletionWithLock(ctx, pin, operation, o.options)
}

func (o *infrastructurePreparationOwner) completeUpgradeInspection(ctx context.Context, pin taskdir.RootPin, operation upgradestate.UpgradeOperationID) (resultErr error) {
	client, eligible, err := pueue.ProbePrivateUpgradeInspectionWithLock(ctx, pin, operation, o.selectUpgradePair, o.options)
	if err != nil || !eligible {
		return err // Historical A/current B is never a mutation candidate.
	}
	if client == nil {
		return &upgradestate.PrivateUpgradeError{ReasonCode: "inspection_edge_pending", Err: upgradestate.ErrPrivateUpgradePending}
	}
	defer func() { resultErr = supervisorprivateadmission.ClosePrivateAdmissionTransition(client, resultErr) }()
	if err := supervisorgroup.CompleteUpgradeInspectionWithLock(ctx, o.store, pin, operation, client, o.options.PrivateGenerationGuard); err != nil {
		return err
	}
	o.observation.RecordReady()
	return nil
}

// Ordinary Ensure retains its existing preparation/start authority. Only after
// that owner succeeds does derived cleanup probe again under fresh EX.
func (o *infrastructurePreparationOwner) prepareOrdinaryUpgradeInspection(ctx context.Context, pin taskdir.RootPin) (infraupgrade.UpgradeOutcome, error) {
	client, err := supervisorprivateadmission.PreparePrivateAdmissionSupervisorContext(ctx, o.lookup, o.store, o.options)
	if err == nil && client != nil {
		var due bool
		due, err = supervisorgroup.UpgradeInspectionCleanupDue(ctx, o.store, "")
		if due && err == nil {
			err = pueue.WithExistingBootstrapLockContext(ctx, o.store.Root, func(locked context.Context) error {
				return o.completeUpgradeInspection(locked, pin, "")
			})
		} else if err == nil {
			o.observation.RecordReady()
		}
	}
	return upgraderesult.Project(upgradestate.PrivateUpgradeObservation{}, supervisorprivateadmission.ClosePrivateAdmissionTransition(client, err))
}

// ReadyCurrent is a distinct, exact-A current-admission request. Historical
// Complete never reaches this path. The first fence uses metadata only; even
// the normal Store's durability probe happens after currency is established.
func (h Host) readyCurrentUpgrade(ctx context.Context, operation infrastructure.Operation, selected infralaunch.LaunchContext, request infraupgrade.UpgradeRequest, guards infrastructure.ResidentGuards, wait infrastructure.DaemonWaitOwner, pin taskdir.RootPin) (outcome infraupgrade.UpgradeOutcome, resultErr error) {
	origin, err := infraorigin.NewOrigin(pin.Root(), pin.RootID())
	if err != nil {
		return outcome, err
	}
	options, _, err := hostoptions.Prepare(origin, operation.Artifacts(), selected, guards, wait, h.callbacks)
	if err != nil {
		return outcome, err
	}
	lookup := installation.ExecutableLookup{InitialExecutable: selected.SupervisorExecutable, Environment: []string{}, AcceptedBootstrapPair: installation.BootstrapPair{Client: selected.SupervisorExecutable, Daemon: filepath.Join(filepath.Dir(selected.SupervisorExecutable), "pueued")}}
	selector := func(context.Context) (string, string, error) {
		return installation.ResolvePrivateSupervisorExecutables(lookup)
	}
	var owner *infrastructurePreparationOwner
	defer func() {
		if owner != nil {
			outcome.Disposition = owner.disposition()
			resultErr = owner.close(resultErr)
		}
	}()
	var observed upgradestate.PrivateUpgradeObservation
	acquired, err := pueue.TryWithPrivateTransition(ctx, pin.Root(), func() error {
		return pueue.WithExistingBootstrapLockContext(ctx, pin.Root(), func(locked context.Context) error {
			var fenceErr error
			if _, fenceErr = authorizeInstallation(pin, request, selected.SupervisorExecutable); fenceErr != nil {
				return fenceErr
			}
			observed, fenceErr = pueue.CheckPrivateUpgradeReadyCurrentWithLock(locked, pin, upgradestate.UpgradeOperationID(request.OperationID), selector, options)
			if fenceErr != nil {
				return fenceErr
			}
			owner, fenceErr = h.openPreparation(locked, operation, selected, guards, wait)
			if fenceErr != nil {
				return fenceErr
			}
			return owner.prepareReadyCurrentLocked(locked, pin, observed)
		})
	})
	if !acquired && err == nil {
		err = &upgradestate.PrivateUpgradeError{ReasonCode: "current_admission_busy", Err: upgradestate.ErrPrivateUpgradePending}
	}
	return upgraderesult.Project(observed, err)
}

func (o *infrastructurePreparationOwner) prepareReadyCurrentLocked(ctx context.Context, pin taskdir.RootPin, expected upgradestate.PrivateUpgradeObservation) (resultErr error) {
	client, err := supervisorprivateadmission.PreparePrivateAdmissionTransition(ctx, o.lookup, o.store, o.options)
	defer func() { resultErr = supervisorprivateadmission.ClosePrivateAdmissionTransition(client, resultErr) }()
	if err != nil {
		return err
	}
	if client == nil {
		return task.ErrEvidenceFault
	}
	observed, err := pueue.CheckPrivateUpgradeReadyCurrentWithLock(ctx, pin, expected.OperationID, o.selectUpgradePair, o.options)
	if err != nil || observed != expected || client.Binding() != expected.Target {
		return prooferr.Classify(taskfault.ErrIdentityMismatch, err)
	}
	if err = supervisorgroup.CompleteUpgradeInspectionWithLock(ctx, o.store, pin, expected.OperationID, client, o.options.PrivateGenerationGuard); err != nil {
		return err
	}
	o.observation.RecordReady()
	return nil
}

func authorizeInstallation(pin taskdir.RootPin, request infraupgrade.UpgradeRequest, selected string) (*activation.Change, error) {
	state, err := activation.Read()
	if err != nil {
		return nil, err
	}
	change := state.ForRoot(pin.Root())
	if err = change.Authorize(request); err != nil {
		return nil, upgradestate.Pending("installation_upgrade_pending", nil)
	}
	if change.Paused() && change.Phase == activation.Granted {
		layout, inspectErr := installselector.Inspect(change.Installation)
		if inspectErr != nil {
			return nil, inspectErr
		}
		target, resolveErr := filepath.EvalSymlinks(filepath.Join(change.Target, "pueue"))
		if resolveErr != nil {
			return nil, resolveErr
		}
		if layout.Previous != change.Target || selected != target {
			return nil, upgradestate.Pending("installation_upgrade_pending", nil)
		}
	}
	return change, nil
}

func checkMigration(ctx context.Context, pin taskdir.RootPin) error {
	reason, err := drainstate.UnlinkedMigration(ctx, pin)
	if err != nil || reason == "" {
		return err
	}
	return upgradestate.Pending(reason, nil)
}
