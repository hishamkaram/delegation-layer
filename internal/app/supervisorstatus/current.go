package supervisorstatus

import (
	"context"
	"errors"
	"os"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorreadiness"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorclient "github.com/hishamkaram/delegation-layer/internal/supervisor/client"

	maintenanceattribution "github.com/hishamkaram/delegation-layer/internal/app/supervisormaintenance/attribution"
	maintenanceobservation "github.com/hishamkaram/delegation-layer/internal/app/supervisormaintenance/observation"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func withoutGroup(ctx context.Context, root string, lookup func() installation.ExecutableLookup, options pueue.Options, response controlresponse.Envelope, store *taskdir.Store) (result controlresponse.Envelope, exitCode int, resultErr error) {
	if observed, code, cause, done := privateSupervisorConfigStatus(root, response); done {
		return observed, code, cause
	}

	currentOwner, currentErr := supervisorclient.AcquireClient(Current(ctx, root, lookup, options))
	cleanupCause := currentErr
	defer func() { supervisorclient.CloseOwnerMaintenance(currentOwner, cleanupCause) }()
	if currentErr != nil {
		response.SupervisorControl.State = supervisorreadiness.State(true, false)
		response.SupervisorControl.LegacyReachability = "incompatible"
		response.SupervisorControl.ActiveWork = "unknown"
		response.SupervisorControl.NextAction = "run_supervisor_migrate"
		return response, 1, errors.New("private supervisor could not be verified")
	}
	current := currentOwner.Client()
	logicalDrift, err := bindingrecord.LogicalDrift(root, current.Binding())
	if err != nil {
		return supervisorview.Cause(response, "private supervisor identity could not be inspected", err, 1)
	}
	ready, readyErr := current.Reachable(ctx)
	cleanupCause = readyErr
	if readyErr != nil {
		return supervisorreadiness.Unavailable(response, logicalDrift, false, readyErr)
	}
	if !ready {
		saved, found, savedErr := bindingrecord.Read(root)
		if savedErr != nil {
			return supervisorview.Cause(response, "private supervisor identity could not be inspected", savedErr, 1)
		}
		if found && saved.ExecutableIdentity != execidentity.ExecutableIdentityInstalledPathV1 {
			response.SupervisorControl.State = "legacy_present"
			response.SupervisorControl.NextAction = "run_supervisor_migrate"
			return legacyWork(ctx, root, options, response, saved, current.Binding().ClientExecutable)
		}
		return supervisorreadiness.Unavailable(response, logicalDrift, false, nil)
	}
	response.SupervisorControl.State = supervisorreadiness.State(logicalDrift, true)
	response.SupervisorControl.LegacyReachability = "ready"
	snapshot, snapshotErr := current.Snapshot(ctx)
	if snapshotErr != nil {
		cleanupCause = snapshotErr
		return supervisorview.Cause(response, "private supervisor status could not be read", snapshotErr, 1)
	}
	maintenanceBinding, bindingErr := maintenanceattribution.Binding(root, current.Binding())
	if bindingErr != nil {
		return supervisorview.Cause(response, "private supervisor identity could not be inspected", bindingErr, 1)
	}
	if err := maintenanceobservation.Observe(ctx, store, maintenanceBinding, snapshot.Jobs, response.SupervisorControl); err != nil {
		return supervisorview.Maintenance(response, "private supervisor maintenance could not be inspected", err)
	}
	if !logicalDrift {
		if observed, code, cause, done := admissionStatus(ctx, store, lookup, options, response, false); done {
			return observed, code, cause
		}
	}
	response.SupervisorControl.NextAction = supervisorreadiness.NextAction(logicalDrift, response.SupervisorControl.ActiveWork)
	return response, 0, nil
}

// Config absence and read faults are distinct from live admission readiness.
func privateSupervisorConfigStatus(root string, response controlresponse.Envelope) (controlresponse.Envelope, int, error, bool) {
	_, err := os.Stat(supervisorroot.ConfigPath(root))
	switch {
	case err == nil:
		return controlresponse.Envelope{}, 0, nil, false
	case errors.Is(err, os.ErrNotExist):
		envelope, code, cause := supervisorview.NotInitialized(response)
		return envelope, code, cause, true
	default:
		envelope, code, cause := supervisorview.Failure(response, "private supervisor state could not be inspected", 1)
		return envelope, code, cause, true
	}
}

func Current(ctx context.Context, root string, lookup func() installation.ExecutableLookup, options pueue.Options) (*pueue.Client, error) {
	clientExecutable, _, err := installation.ResolvePrivateSupervisorExecutables(lookup())
	if err != nil {
		return nil, err
	}
	return pueue.Bind(ctx, clientExecutable, supervisorroot.ConfigPath(root), options)
}
