package supervisorstatus

import (
	"context"
	"errors"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorfailure"
	maintenanceobservation "github.com/hishamkaram/delegation-layer/internal/app/supervisormaintenance/observation"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorreadiness"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorstatus/internal/migrationphase"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisorclient "github.com/hishamkaram/delegation-layer/internal/supervisor/client"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

var errSupervisorCleanup = errors.New("supervisor migration client cleanup failed")

func legacyWork(ctx context.Context, root string, options pueue.Options, response controlresponse.Envelope, legacy supervisorref.SupervisorRef, fallbackClient string) (result controlresponse.Envelope, exitCode int, resultErr error) {
	clientOwner, err := supervisorclient.AcquireClient(pueue.BindSavedForMigrationWithClient(ctx, legacy, fallbackClient, options))
	cleanupCause := err
	defer func() {
		if cleanupErr := clientOwner.CloseAfterPending(cleanupCause); cleanupErr != nil {
			// Supervisor JSON is a stable control surface. Keep cleanup details,
			// including temporary config paths, out of it.
			resultErr = supervisorfailure.Fixed(errSupervisorCleanup.Error(), errors.Join(errSupervisorCleanup, resultErr, cleanupErr))
			exitCode = 1
			result.SetError(resultErr)
			// A cleanup fault invalidates guidance selected before cleanup.
			result.SupervisorControl.NextAction = "stop_and_report"
		}
	}()
	if err != nil {
		response.SupervisorControl.LegacyReachability = "unreachable"
		return response, 1, errors.Join(errors.New("legacy supervisor requires managed migration"), err)
	}
	client := clientOwner.Client()
	ready, probeErr := client.Reachable(ctx)
	if probeErr != nil {
		cleanupCause = probeErr
		response.SupervisorControl.LegacyReachability = "incompatible"
		return response, 1, errors.New("legacy supervisor could not be verified")
	}
	if !ready {
		if legacy.ExecutableIdentity != execidentity.ExecutableIdentityInstalledPathV1 {
			resumePending, phaseErr := migrationphase.Pending(ctx, root)
			if phaseErr != nil {
				cleanupCause = phaseErr
				response.SupervisorControl.NextAction = "stop_and_report"
				return supervisorview.Cause(response, "private supervisor migration state could not be inspected", phaseErr, 1)
			}
			if !resumePending {
				return supervisorreadiness.Unavailable(response, true, true, nil)
			}
		}
		response.SupervisorControl.LegacyReachability = "unreachable"
		return response, 1, errors.New("legacy supervisor requires managed migration")
	}
	response.SupervisorControl.LegacyReachability = "ready"
	snapshot, snapshotErr := client.Snapshot(ctx)
	if snapshotErr != nil {
		cleanupCause = snapshotErr
		return supervisorview.Failure(response, "legacy supervisor status could not be read", 1)
	}
	if err := maintenanceobservation.ObserveAtRoot(ctx, root, legacy, snapshot.Jobs, response.SupervisorControl); err != nil {
		return supervisorview.Maintenance(response, "legacy supervisor maintenance could not be inspected", err)
	}
	if response.SupervisorControl.ActiveWork == "none" {
		response.SupervisorControl.NextAction = "run_supervisor_migrate"
	} else {
		response.SupervisorControl.NextAction = "wait_for_legacy_work"
	}
	return response, 0, nil
}
