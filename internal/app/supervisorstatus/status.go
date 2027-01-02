package supervisorstatus

import (
	"context"
	"errors"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorfailure"
	maintenanceguidance "github.com/hishamkaram/delegation-layer/internal/app/supervisormaintenance/guidance"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorstatus/internal/migrationphase"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"
	upgradestatus "github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/status"
	"github.com/hishamkaram/delegation-layer/internal/app/upgradejournal"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	supervisorgen "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/entryrefusal"
)

// Observe reports the supervisor of an open state root. Only some replies come
// from a maintenance scan, which refuses an entry that might be hidden work. A
// retained upgrade or a supervisor that is absent or unreachable has none, so
// every reply gets the same listing check.
func Observe(ctx context.Context, store *taskdir.Store, root string, lookup func() installation.ExecutableLookup, options pueue.Options, response controlresponse.Envelope) (controlresponse.Envelope, int, error) {
	result, code, cause := observe(ctx, store, root, lookup, options, response)
	return withListings(ctx, store, result, code, cause)
}

// withListings names an entry that stops supervisor commands, unless the reply
// already does. It keeps the reply's own facts and failure. A root that another
// command holds and an observation that ran out of time say nothing about an
// entry, so they change nothing. Beside a failure, any other listing fault adds
// no words, but stays in the error, because it can own a lease that the listing
// could not release.
func withListings(ctx context.Context, store *taskdir.Store, response controlresponse.Envelope, code int, cause error) (controlresponse.Envelope, int, error) {
	control := response.SupervisorControl
	if control.FirstBlocker != nil && control.FirstBlocker.Entry != "" {
		return response, code, cause
	}
	err := store.CheckListingsContext(ctx)
	if err == nil || maintenance.MaintenanceBusy(err) || prooferr.ContextInterruptionOnly(err) {
		return response, code, cause
	}
	named := entryrefusal.Of(err) != nil
	if cause != nil && !named {
		return response, code, supervisorfailure.Fixed(cause.Error(), errors.Join(cause, err))
	}
	control.MigrationReadiness = "unknown"
	control.FirstBlocker = maintenance.RuntimeMaintenanceBlocker(err, false)
	if cause != nil {
		// The next step answers the failure. It can work beside the entry, and
		// its command refuses the entry itself if it lists the folders.
		return response, code, supervisorfailure.AfterDiagnostic(cause.Error(), cause, err)
	}
	if named && worksBesideEntry(control) {
		return response, code, nil
	}
	control.NextAction = "stop_and_report"
	return supervisorview.Maintenance(response, "supervisor maintenance observation failed", err)
}

// worksBesideEntry reports whether the next step of a clean reply is still right
// when an entry stops the listings. A withdrawal and a look at an installation
// upgrade list nothing. A migration lists for the last time before it stops the
// old supervisor, and then must finish. Until then its command refuses the entry
// itself.
func worksBesideEntry(control *controlresponse.SupervisorControl) bool {
	switch control.NextAction {
	case "repeat_abandon_upgrade", "inspect_installation_upgrade":
		return true
	case "run_supervisor_ensure_owner":
		return control.MigrationPhase == string(upgradestate.UpgradeMigrating)
	}
	return false
}

func observe(ctx context.Context, store *taskdir.Store, root string, lookup func() installation.ExecutableLookup, options pueue.Options, response controlresponse.Envelope) (controlresponse.Envelope, int, error) {
	response.RootID = store.RootID
	if observed, found, observeErr := upgradejournal.Active(ctx, store); observeErr != nil {
		return supervisorview.Cause(response, "supervisor upgrade journal could not be inspected", observeErr, 1)
	} else if found {
		return upgradestatus.Status(ctx, store, lookup, options, response, observed)
	}
	initial := *response.SupervisorControl
	result, code, cause := fromStore(ctx, root, lookup, options, response, store)
	// Admission can see a drain that began after the first journal read.
	// Only that verdict, without a joined fault, permits a fresh observation.
	if prooferr.AllErrorCauses(cause, func(err error) bool { return errors.Is(err, upgradestate.ErrPrivateUpgradePending) }) {
		observed, found, err := upgradejournal.Active(ctx, store)
		if err != nil {
			return result, code, errors.Join(cause, err)
		}
		if found {
			response.SupervisorControl = &initial
			return upgradestatus.Status(ctx, store, lookup, options, response, observed)
		}
	}
	if code == 0 && cause == nil {
		maintenanceguidance.ApplyGuidance(result.SupervisorControl)
	}
	return result, code, cause
}

func fromStore(ctx context.Context, root string, lookup func() installation.ExecutableLookup, options pueue.Options, response controlresponse.Envelope, store *taskdir.Store) (controlresponse.Envelope, int, error) {
	controlContext := ctx
	seed, _, err := inspectiongroup.ReadGroupHead(controlContext, store)
	if task.RecordAbsent(err) {
		return withoutGroup(controlContext, root, lookup, options, response, store)
	}
	if err != nil {
		return supervisorview.Cause(response, "supervisor migration journal could not be read", err, 1)
	}
	if !supervisorroot.IsPrivateConfig(root, seed.Supervisor.ConfigPath) {
		response.SupervisorControl.State = "external"
		response.SupervisorControl.LegacyReachability = "not_managed"
		response.SupervisorControl.ActiveWork = "unknown"
		response.SupervisorControl.NextAction = "run_supervisor_migrate"
		return response, 0, nil
	}
	resolution, err := supervisorgen.ResolveGeneration(controlContext, store, seed.Supervisor)
	if err != nil {
		return migrationphase.ResolutionFailure(ctx, root, response, seed.Supervisor.ExecutableIdentity, err)
	}
	active := resolution.GroupHead
	if !resolution.GroupPresent || active.Supervisor != resolution.Active {
		active = supervisorgen.InspectionGroup(store.RootID, resolution.Active)
	}
	migrated := !resolution.GroupCleanupDue && (resolution.GroupMigrated || (resolution.PrivateAuthority && seed.Supervisor != resolution.Active))
	result, code, cause := withGroup(controlContext, root, lookup, options, response, active, migrated, store)
	if resolution.GroupCleanupDue && code == 0 && cause == nil {
		result.SupervisorControl.State = "legacy_present"
		result.SupervisorControl.NextAction = "run_supervisor_migrate"
	}
	return result, code, cause
}
