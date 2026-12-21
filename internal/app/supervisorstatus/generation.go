package supervisorstatus

import (
	"context"
	"errors"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorreadiness"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	supervisorclient "github.com/hishamkaram/delegation-layer/internal/supervisor/client"
	supervisorcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/control"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"

	maintenanceobservation "github.com/hishamkaram/delegation-layer/internal/app/supervisormaintenance/observation"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func withGroup(ctx context.Context, root string, lookup func() installation.ExecutableLookup, options pueue.Options, response controlresponse.Envelope, legacy grouprecord.GroupRequestRecord, migrated bool, store *taskdir.Store) (result controlresponse.Envelope, exitCode int, resultErr error) {
	currentOwner, currentErr := supervisorclient.AcquireClient(Current(ctx, root, lookup, options))
	cleanupCause := currentErr
	defer func() { supervisorclient.CloseOwnerMaintenance(currentOwner, cleanupCause) }()
	current := currentOwner.Client()
	if currentErr != nil && current != nil {
		response.SupervisorControl.State = "unavailable"
		response.SupervisorControl.LegacyReachability = "incompatible"
		response.SupervisorControl.ActiveWork = "unknown"
		response.SupervisorControl.NextAction = "stop_and_report"
		return response, 1, errors.Join(errors.New("private supervisor could not be verified"), currentErr)
	}
	currentMatches := currentErr == nil && supervisorref.SameSupervisorIdentity(current.Binding(), legacy.Supervisor)
	currentReady := false
	if currentMatches {
		currentReady, currentErr = current.Reachable(ctx)
		cleanupCause = currentErr
	}
	if currentMatches && currentReady {
		snapshot, snapshotErr := current.Snapshot(ctx)
		if snapshotErr != nil {
			cleanupCause = snapshotErr
			return supervisorview.Failure(response, "private supervisor status could not be read", 1)
		}
		if err := maintenanceobservation.Observe(ctx, store, legacy.Supervisor, snapshot.Jobs, response.SupervisorControl); err != nil {
			return supervisorview.Maintenance(response, "private supervisor maintenance could not be inspected", err)
		}
		if observed, code, cause, done := admissionStatus(ctx, store, lookup, options, response, migrated); done {
			return observed, code, cause
		}
	}
	if observed, code, cause, done := supervisorreadiness.Legacy(response, migrated, currentMatches, currentReady, currentErr); done {
		return observed, code, cause
	}
	if currentMatches {
		if legacy.Supervisor.ExecutableIdentity != execidentity.ExecutableIdentityInstalledPathV1 {
			return legacyWork(ctx, root, options, response, legacy.Supervisor, current.Binding().ClientExecutable)
		}
		response.SupervisorControl.LegacyReachability = "unreachable"
		return response, 1, errors.New("legacy supervisor requires managed migration")
	}
	fallbackClient := ""
	if current != nil {
		fallbackClient = current.Binding().ClientExecutable
	}
	return legacyWork(ctx, root, options, response, legacy.Supervisor, fallbackClient)
}

// Migration completion is history. Current scheduling readiness is derived
// passively from the canonical generation and selected installed transport.
func admissionStatus(ctx context.Context, store *taskdir.Store, lookup func() installation.ExecutableLookup, options pueue.Options, response controlresponse.Envelope, migrated bool) (controlresponse.Envelope, int, error, bool) {
	if migrated {
		response.SupervisorControl.MigrationPhase = "complete"
	}
	published, found, err := bindingrecord.Read(store.Root)
	if err != nil {
		envelope, code, cause := supervisorview.Cause(response, "private supervisor identity could not be inspected", err, 1)
		return envelope, code, cause, true
	}
	// Historical generations retain their observation and explicit-migration
	// policy. Fresh installed-generation admission readiness is a separate fact.
	if !found || published.ExecutableIdentity != execidentity.ExecutableIdentityInstalledPathV1 {
		return controlresponse.Envelope{}, 0, nil, false
	}
	readiness, err := (supervisorcontrol.ControlRuntime{Options: options, Lookup: lookup()}).ObserveAdmission(ctx, store)
	if err != nil {
		response.SupervisorControl.NextAction = "stop_and_report"
		if prooferr.DecisionIs(err, queueprotocol.ErrPrivateSupervisorMigrationRequired) {
			response.SupervisorControl.NextAction = "run_supervisor_migrate"
		}
		envelope, code, cause := supervisorview.Cause(response, "private supervisor admission readiness could not be verified", err, 1)
		return envelope, code, cause, true
	}
	if readiness == privateadmission.AdmissionReady {
		return controlresponse.Envelope{}, 0, nil, false
	}
	response.SupervisorControl.State = "unavailable"
	response.SupervisorControl.LegacyReachability = "ready"
	if readiness == privateadmission.AdmissionSchedulingRefreshRequired {
		response.SupervisorControl.ReasonCode = string(infrapreparation.PreparationReasonSchedulingRefreshRequired)
	}
	response.SupervisorControl.NextAction = "run_supervisor_ensure_owner"
	envelope, code, cause := supervisorview.Failure(response, "Supervisor admission is not ready; prepare its owner to verify scheduling evidence.", 1)
	return envelope, code, cause, true
}
