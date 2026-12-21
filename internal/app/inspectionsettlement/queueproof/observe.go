package queueproof

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/migrationtarget"
	inspectionmaintenance "github.com/hishamkaram/delegation-layer/internal/inspection/contract/maintenance"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	supervisorenv "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration/environment"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/quiescence/inspectionqueue"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Observe(ctx context.Context, store *taskdir.Store, operation *inspectionop.Operation, control func() pueue.Options, lookup func() installation.ExecutableLookup) (queue inspectionmaintenance.MaintenanceQueue, resultErr error) {
	request := operation.Request()
	options := supervisorenv.OptionsWithEnvironment(control(), request.Binding.Environment)
	client, err := pueue.ProbeSavedPrivateMaintenanceWithLock(ctx, store.Root, request.Binding.Supervisor, options, func(context.Context) (string, string, error) { return migrationtarget.Pair(lookup()) })
	if err != nil {
		return queue, err
	}
	if client == nil {
		return queue, &controlfact.ControlFactError{ResourceKind: "inspection", ResourceID: request.IdentityID(), FactKind: "queue_observation", Name: request.Label, ReasonCode: "supervisor_unobservable", NextAction: "inspect_supervisor", Cause: queueprotocol.ErrUnknown}
	}
	defer func() { resultErr = errors.Join(resultErr, client.CloseAfterPending(resultErr)) }()
	snapshot, err := client.Snapshot(ctx)
	if err != nil {
		return queue, err
	}
	return inspectionqueue.ObserveInspectionMaintenanceQueue(ctx, store, request.Binding.Supervisor, client.Binding(), request.Label, snapshot.Jobs)
}
