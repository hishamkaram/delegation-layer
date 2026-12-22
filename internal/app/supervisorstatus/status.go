package supervisorstatus

import (
	"context"
	"errors"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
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
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Observe(ctx context.Context, store *taskdir.Store, root string, lookup func() installation.ExecutableLookup, options pueue.Options, response controlresponse.Envelope) (controlresponse.Envelope, int, error) {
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
